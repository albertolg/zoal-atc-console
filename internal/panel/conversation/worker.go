package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Listeners is every flight the console knows, so a line said on a frequency
// reaches the record of every other aircraft tuned to it.
type Listeners interface {
	List(ctx context.Context) ([]flight.Record, error)
}

type WorkerConfig struct {
	Consumer string
	event.Pace
	// Freshness is how recently an aircraft must have reported a frequency to
	// be taken as listening on it.
	Freshness time.Duration
	Now       func() time.Time
	// Listeners, when set, puts what is said on a frequency in the record of
	// every other aircraft listening there.
	Listeners Listeners
}

// Worker writes the record from the two places words exist.
//
// Both are read through their own consumer group, which takes nothing away from
// the workers that act on the same streams: transcripts still reach routing and
// outcomes still reach transmission. That is the difference between this and
// the dashboard's rule against consumer groups — the dashboard follows a
// diagnostic journal, while this is a durable projection a pilot reads back, and
// losing lines out of it because a console restarted is not acceptable in the
// way losing dashboard telemetry is.
type Worker struct {
	record    Log
	stream    event.Stream
	config    WorkerConfig
	log       *slog.Logger
	listeners Listeners
}

func NewWorker(record Log, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if record == nil || stream == nil {
		return nil, fmt.Errorf("conversation: a record and an event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("conversation: worker consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(16)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{record: record, stream: stream, config: cfg, log: log, listeners: cfg.Listeners}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	streams := w.streams()
	pace := w.config.Pace
	// One wait shared between the streams, so a quiet one does not hold up a
	// busy one for the whole of it.
	pace.ReadBlock /= time.Duration(len(streams))
	if pace.ReadBlock <= 0 {
		pace.ReadBlock = time.Millisecond
	}
	subscriptions := make([]event.Subscription, 0, len(streams))
	for _, stream := range streams {
		subscriptions = append(subscriptions, event.Subscription{
			Stream: stream, Group: ConsumerGroup, Consumer: w.config.Consumer, Pace: pace,
		})
	}
	return event.FollowEach(ctx, w.stream, subscriptions, func(from event.Subscription) event.Handler {
		return event.Each(func(ctx context.Context, delivery event.Delivery) error {
			return w.Process(ctx, from.Stream, delivery)
		})
	})
}

const ConsumerGroup = "conversation-writers"

// streams is every queue this worker reads: what the pilots said, and what the
// controllers said back as it went on the air.
//
// Not the controllers' outcome streams. An outcome is a decision, and on a busy
// frequency it waits minutes in line before anybody says it; a line written
// and shown from the decision put words on a pilot's HUD that the radio would
// not say for three minutes (transmission.AiredStream).
func (w *Worker) streams() []string {
	return []string{turn.CompletedStream, flight.SessionEndedStream, transmission.AiredStream}
}

// Process records one line. A message it cannot read is acknowledged rather
// than dead-lettered: this is a record of work somebody else already did, and
// refusing it here would raise an alarm about a queue that is not the one with
// the problem.
func (w *Worker) Process(ctx context.Context, stream string, delivery event.Delivery) error {
	if delivery.Event.Type == event.TypeFlightSessionEnded {
		var ended flight.SessionEnded
		if err := json.Unmarshal(delivery.Event.Payload, &ended); err == nil && ended.FlightID != "" {
			from := ended.At
			if from.IsZero() {
				from = delivery.Event.OccurredAt
			}
			if err := w.record.Clear(ctx, ended.FlightID, from); err != nil {
				return err
			}
		}
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}
	entryID, flightID, entry, channel, ok := w.line(delivery.Event)
	if !ok {
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}
	if err := w.record.Append(ctx, flightID, entryID, entry); err != nil {
		// Unacknowledged, so another instance writes it. A missing line in a
		// pilot's own record is the failure this whole package exists against.
		return err
	}
	w.show(ctx, flightID, entry)
	if err := w.overheard(ctx, flightID, entryID, entry, channel); err != nil {
		return err
	}
	return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
}

// overheard is the same line in the record of every other aircraft tuned to
// the frequency it was said on and in range of it. A pilot's call is labelled with their
// callsign, a controller's transmission with who it was for.
func (w *Worker) overheard(ctx context.Context, flightID, entryID string, entry Entry, channel contract.FrequencyHz) error {
	if w.listeners == nil || channel == 0 {
		return nil
	}
	records, err := w.listeners.List(ctx)
	if err != nil {
		return err
	}
	callsign := ""
	for _, record := range records {
		if record.ID == flightID {
			callsign = record.Callsign
		}
	}
	heard := entry
	heard.Overheard = true
	heard.Generation, heard.Delivered = 0, false
	if heard.Kind == SpeakerPilot {
		heard.SpokenBy = contract.Role(callsign)
	} else {
		heard.AddressedTo = callsign
	}
	now := w.config.Now()
	for _, record := range flight.Listening(records, flightID, channel, w.config.Freshness, now) {
		if err := w.record.Append(ctx, record.ID, entryID, heard); err != nil {
			return err
		}
		w.show(ctx, record.ID, heard)
	}
	return nil
}

// show puts one line in front of the pilot as it is said.
//
// The record alone is not enough, and the difference is the whole reason this
// exists: the panel's radio log is fed by pushed events and by nothing else —
// it never polls — so a console that only answers when asked leaves a pilot
// watching an empty window while their clearance scrolls past in a log file.
//
// One entry per event, because that is what the page appends. Sent with no
// epoch, so it reaches whoever holds the socket now rather than being fenced to
// the connection that was open when the words were said: a record is not a
// clearance, and a pilot who reconnected still wants to read it.
func (w *Worker) show(ctx context.Context, flightID string, entry Entry) {
	body, err := json.Marshal(entry)
	if err != nil {
		return
	}
	stamp := entry.At.UTC().Format(time.RFC3339Nano)
	w.push(ctx, flightID, "conversation:"+flightID+":"+stamp+":"+entry.Kind,
		wire.NewGUIEvent(PanelEvent, body))
	if entry.Kind == SpeakerATC && !entry.Overheard {
		// The same words again under the name the client watches for a toast.
		// Not for somebody else's clearance: that is heard on the frequency,
		// and a pop-up for every transmission to every aircraft is noise.
		// A pilot with the panel closed is the case a notification is for, and
		// it is the one case the radio log cannot cover.
		w.push(ctx, flightID, "conversation:"+flightID+":"+stamp+":notify",
			wire.NewGUIEvent(SpokenEvent, body))
	}
}

func (w *Worker) push(ctx context.Context, flightID, id string, frame wire.Frame) {
	envelope, err := gateway.NewEgressEnvelope(id, w.config.Now(), flightID, 0, frame)
	if err != nil {
		w.log.Warn("radio line not shown to the pilot", "flight_id", flightID, "error", err)
		return
	}
	if _, err := w.stream.Publish(ctx, gateway.EgressStream(flightID), envelope); err != nil {
		// Best effort on purpose. The line is already in the record, and
		// failing the whole append because a panel did not see it would cost
		// the pilot the thing that actually matters.
		w.log.Warn("radio line not shown to the pilot", "flight_id", flightID, "error", err)
	}
}

// line turns one event into one thing said, or reports that it was neither.
// The channel it answers is the one others heard it on, and none for datalink,
// which is not on the air: the line is its own pilot's and nobody else's.
func (w *Worker) line(envelope event.Envelope) (string, string, Entry, contract.FrequencyHz, bool) {
	switch envelope.Type {
	case event.TypeTurnCompleted:
		var completed turn.Completed
		if err := json.Unmarshal(envelope.Payload, &completed); err != nil {
			return "", "", Entry{}, 0, false
		}
		text := strings.TrimSpace(completed.Transcript.Text)
		if text == "" {
			// A turn with no words in it. The pilot keyed up and said nothing,
			// or said nothing the transcriber could hear; either way there is
			// no line to show them.
			return "", "", Entry{}, 0, false
		}
		entry := Entry{
			Kind: SpeakerPilot, Text: text, At: completed.CompletedAt,
			TurnID: completed.TurnID, FrequencyHz: completed.Radio.FrequencyHz,
		}
		if said := strings.TrimSpace(completed.Transcript.Said); said != "" && said != text {
			// A call by button in the pilot's language: the chat shows what
			// they heard themselves say, and a model reads the English.
			entry.Text, entry.English = said, text
		}
		return completed.TurnID + ":said", completed.FlightID, entry,
			onAir(completed.Radio.FrequencyHz, completed.Transcript.Datalink), true

	case event.TypeControllerOutcome:
		var outcome atcruntime.OutcomeEvent
		if err := json.Unmarshal(envelope.Payload, &outcome); err != nil {
			return "", "", Entry{}, 0, false
		}
		spoken := outcome.Outcome.Transmission
		if spoken == nil || strings.TrimSpace(spoken.Said()) == "" {
			// A controller that decided to say nothing is the common case and
			// there is nothing to write down about it.
			return "", "", Entry{}, 0, false
		}
		at := envelope.OccurredAt
		if at.IsZero() {
			at = w.config.Now()
		}
		return spoken.ID + ":spoken", outcome.FlightID, Entry{
			Kind: SpeakerATC, Text: spoken.Said(), English: english(*spoken), Language: language(*spoken), At: at,
			SpokenBy: outcome.Role, TurnID: envelope.CorrelationID,
			Station: outcome.StationID, FrequencyHz: spoken.FrequencyHz,
		}, onAir(spoken.FrequencyHz, spoken.Datalink), true
	}
	return "", "", Entry{}, 0, false
}

// onAir is the channel a line was heard on, or none for one sent by datalink.
func onAir(channel contract.FrequencyHz, datalink bool) contract.FrequencyHz {
	if datalink {
		return 0
	}
	return channel
}

// english is a transmission's English where the pilot heard another language.
func english(transmission contract.Transmission) string {
	if transmission.Spoken == "" {
		return ""
	}
	return transmission.Text
}

// language is the language a transmission was heard in, where not English.
func language(transmission contract.Transmission) contract.Language {
	if transmission.Spoken == "" {
		return ""
	}
	return transmission.Language
}
