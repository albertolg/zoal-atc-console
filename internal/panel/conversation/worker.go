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

// ChannelListeners is a list that can be read one channel at a time
// (flight.Flights). One that cannot is read whole.
type ChannelListeners interface {
	On(ctx context.Context, flightID string, channel contract.FrequencyHz) ([]flight.Record, error)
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
// the workers that act on the same streams. This is a durable projection, so
// lines must survive a console restart.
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
	// busy one.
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
// frequency it can wait minutes before it is said, so a line written from it
// would be shown long before the pilot hears it (transmission.AiredStream).
func (w *Worker) streams() []string {
	return []string{turn.CompletedStream, flight.SessionEndedStream, transmission.AiredStream}
}

// Process records one line. A message it cannot read is acknowledged, not
// dead-lettered: the component that acts on the stream reports the problem.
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
		// Unacknowledged, so another instance writes it.
		return err
	}
	w.show(ctx, flightID, entry)
	if err := w.overheard(ctx, flightID, entryID, entry, channel); err != nil {
		return err
	}
	return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
}

// overheard is the same line in the record of every other aircraft tuned to the
// frequency it was said on and in range of it. A pilot's call is labelled with
// their callsign, a controller's transmission with who it was for.
func (w *Worker) overheard(ctx context.Context, flightID, entryID string, entry Entry, channel contract.FrequencyHz) error {
	if w.listeners == nil || channel == 0 {
		return nil
	}
	var records []flight.Record
	var err error
	if narrow, ok := w.listeners.(ChannelListeners); ok {
		records, err = narrow.On(ctx, flightID, channel)
	} else {
		records, err = w.listeners.List(ctx)
	}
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
// The panel's radio log is fed only by pushed events, so the record alone would
// leave its window empty.
//
// One entry per event, because that is what the page appends. Sent with no
// epoch, so it reaches whichever connection the pilot has now: a record is not
// a clearance, and a pilot who reconnected still wants to read it.
func (w *Worker) show(ctx context.Context, flightID string, entry Entry) {
	body, err := json.Marshal(entry)
	if err != nil {
		return
	}
	stamp := entry.At.UTC().Format(time.RFC3339Nano)
	w.push(ctx, flightID, "conversation:"+flightID+":"+stamp+":"+entry.Kind,
		wire.NewGUIEvent(PanelEvent, body))
	if entry.Kind == SpeakerATC && !entry.Overheard {
		// The same words again under the name the client watches for a toast,
		// for a pilot with the panel closed. Not for overheard lines, which
		// would raise a pop-up for every transmission on the frequency.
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
		// Best effort: the line is already in the record, and failing here
		// would only write it again.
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
			// A turn with no words in it. Either the pilot said nothing or the
			// transcriber heard nothing; there is no line to show.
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
			// A controller that decided to say nothing is the common case.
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
