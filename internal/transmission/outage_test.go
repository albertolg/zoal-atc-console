package transmission_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

var errDown = errors.New("shared state unreachable")

// tap is the real streams, noting what is acknowledged and refusing to publish
// to one of them while refused names it.
type tap struct {
	*redisstore.Streams
	refused string
	acked   []string
}

func (p *tap) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	if stream == p.refused {
		return "", errDown
	}
	return p.Streams.Publish(ctx, stream, envelope)
}

func (p *tap) Ack(ctx context.Context, stream, group string, ids ...string) error {
	p.acked = append(p.acked, ids...)
	return p.Streams.Ack(ctx, stream, group, ids...)
}

// tappedLine is the real line, which publishes to the streams as well and is
// refused with them.
type tappedLine struct {
	*redisstore.AirtimeStore
	streams *tap
}

func (l *tappedLine) Publish(ctx context.Context, settlement transmission.Settlement) (bool, error) {
	if settlement.Stream == l.streams.refused {
		return false, errDown
	}
	return l.AirtimeStore.Publish(ctx, settlement)
}

// tapped is an arbitrated frequency whose streams can be refused, with on tuned
// to it.
func tapped(t *testing.T, on transmission.Flights, with ...func(*transmission.WorkerConfig)) (*frequency, *tap) {
	t.Helper()
	client := sharedRedis(t)
	f := &frequency{t: t, streams: redisstore.NewStreams(client), airtime: redisstore.NewAirtimeStore(client, 0),
		now: time.Now().UTC().Truncate(time.Millisecond)}
	if on == nil {
		on = &listening{at: f.now}
	}
	streams := &tap{Streams: f.streams}
	cfg := transmission.WorkerConfig{Consumer: "console-a", Roles: []contract.Role{contract.RoleGround},
		Arbiter: &tappedLine{AirtimeStore: f.airtime, streams: streams}, Now: func() time.Time { return f.now }}
	for _, edit := range with {
		edit(&cfg)
	}
	worker, err := transmission.NewWorker(on, redisstore.NewGenerationStore(client),
		redisstore.NewTransmissionLedgerStore(client, 0), streams, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	f.worker = worker
	return f, streams
}

// decided is a committed Ground outcome for flightID.
func decided(t *testing.T, id, flightID string, at time.Time, outcome contract.Outcome) event.Delivery {
	t.Helper()
	envelope, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		InputEventID: id + ":input", Role: contract.RoleGround, FlightID: flightID,
		StationID: airtimeStation, Facility: "CYOW", Outcome: outcome,
	})
	require.NoError(t, err)
	envelope.FlightID, envelope.StationID = flightID, airtimeStation
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// saying is an outcome that says text on the frequency.
func saying(id, text string) contract.Outcome {
	return contract.Outcome{Transmission: &contract.Transmission{
		ID: id, Role: contract.RoleGround, StationID: airtimeStation, FrequencyHz: airtimeChannel,
		Category: contract.CategoryInstruction, Text: text,
	}}
}

// told is every input the Ground position working flightID has been given back.
// Ground reads one stream for every real pilot, so theirs are here as well.
func told(t *testing.T, streams *redisstore.Streams, flightID string) []contract.Input {
	t.Helper()
	stream := atcruntime.InputStreamFor(contract.RoleGround, flightID)
	require.NoError(t, streams.EnsureGroup(t.Context(), stream, "told-test"))
	deliveries, err := streams.ReadNew(t.Context(), stream, "told-test", "reader", 32, 50*time.Millisecond)
	require.NoError(t, err)
	inputs := make([]contract.Input, len(deliveries))
	for i, delivery := range deliveries {
		require.NoError(t, json.Unmarshal(delivery.Event.Payload, &inputs[i]))
	}
	return inputs
}

// An outcome this console can never say goes to the dead-letter stream with the
// reason and is acknowledged, so it neither disappears nor holds up the
// clearances behind it.
func TestAnOutcomeThatCanNeverBeSaidIsKeptWithTheReason(t *testing.T) {
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		spoil  func(*event.Envelope)
		reason string
	}{
		"another event":         {func(e *event.Envelope) { e.Type = event.TypeWeatherReported }, "is not a controller outcome"},
		"from a newer console":  {func(e *event.Envelope) { e.SchemaVersion = event.SchemaVersionV1 + 1 }, "newer console"},
		"an unreadable payload": {func(e *event.Envelope) { e.Payload = json.RawMessage(`["not", "an", "object"]`) }, "decode outcome"},
		"at no time":            {func(e *event.Envelope) { e.OccurredAt = time.Time{} }, "needs a time"},
	} {
		t.Run(name, func(t *testing.T) {
			f, streams := tapped(t, nil)
			delivery := decided(t, "spoiled", airtimeFlight, now, saying("taxi-1", "TEST123, taxi via Alpha."))
			tc.spoil(&delivery.Event)

			require.NoError(t, f.worker.Process(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround), delivery))

			assert.Empty(t, f.spoken())
			assert.Equal(t, []string{"1-0"}, streams.acked)
			require.NoError(t, f.streams.EnsureGroup(t.Context(), transmission.DeadLetterStream, "dead-test"))
			dead, err := f.streams.ReadNew(t.Context(), transmission.DeadLetterStream, "dead-test", "reader", 8, 50*time.Millisecond)
			require.NoError(t, err)
			require.Len(t, dead, 1)
			var letter atcruntime.DeadLetter
			require.NoError(t, json.Unmarshal(dead[0].Event.Payload, &letter))
			assert.Equal(t, "spoiled", letter.EventID)
			assert.Equal(t, "1-0", letter.EntryID)
			assert.Contains(t, letter.Reason, tc.reason)
		})
	}
}

// A clearance that could not be put on its way keeps its place in line, and is
// said once, ahead of what was decided after it, when it can be.
func TestATransmissionThatCouldNotBeSentKeepsItsPlaceInLine(t *testing.T) {
	f, streams := tapped(t, nil)
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	streams.refused = gateway.EgressStream(airtimeFlight)

	require.ErrorIs(t, f.worker.Process(t.Context(), stream,
		decided(t, "taxi-1", airtimeFlight, f.now, saying("taxi-1", "TEST123, taxi via Alpha."))), errDown)
	assert.Empty(t, f.spoken())
	assert.Empty(t, f.aired(), "nor recorded as said")

	streams.refused = ""
	require.NoError(t, f.worker.Process(t.Context(), stream,
		decided(t, "taxi-2", airtimeFlight, f.now.Add(time.Second), saying("taxi-2", "TEST123, hold short of Bravo."))))
	assert.Equal(t, []string{"TEST123, taxi via Alpha.", "TEST123, hold short of Bravo."}, f.spoken())
}

// Something in line that has no words to say is taken out of it. Left there it
// would be the next thing to say for ever, and the frequency would be silent.
func TestAnEntryWithNothingToSayDoesNotSilenceTheFrequency(t *testing.T) {
	for name, payload := range map[string]string{
		"unreadable": `["not", "an", "object"]`,
		"wordless":   `{"flight_id": "flight-a", "role": "ground"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := tapped(t, nil)
			spoiled := decided(t, "spoiled", airtimeFlight, f.now, contract.Outcome{}).Event
			spoiled.Payload = json.RawMessage(payload)
			require.NoError(t, f.airtime.Wait(t.Context(), transmission.Waiting{
				ID: "spoiled", Station: airtimeStation, Duty: transmission.DutyImmediate, QueuedAt: f.now, Decided: spoiled,
			}))

			f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
			assert.Equal(t, []string{"TEST123, taxi via Alpha."}, f.spoken())
			lined, err := f.airtime.Lined(t.Context())
			require.NoError(t, err)
			assert.Empty(t, lined, "nothing is left waiting")
		})
	}
}

// An overhearing pilot who could not be sent the words will never say they
// have heard them. They are let off at once, so an AI aircraft waits only on
// those who will.
func TestAPilotWhoCouldNotBeSentTheWordsIsNotWaitedFor(t *testing.T) {
	const addressee = flight.SimulatedPrefix + "JZA450"
	now := time.Now().UTC().Truncate(time.Millisecond)
	on := &aFrequency{records: []flight.Record{
		tunedIn(now, addressee, airtimeChannel), tunedIn(now, "reached", airtimeChannel, wire.CapabilityHeardAck),
		tunedIn(now, "missed", airtimeChannel, wire.CapabilityHeardAck),
	}}

	t.Run("a controller's transmission", func(t *testing.T) {
		hearings := redisstore.NewHearingStore(sharedRedis(t))
		f, streams := tapped(t, on, func(cfg *transmission.WorkerConfig) { cfg.Hearings = hearings })
		streams.refused = gateway.EgressStream("missed")
		require.NoError(t, f.worker.Process(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround),
			decided(t, "taxi-1", addressee, f.now, saying("taxi-1", "Jazz four fifty, taxi via Alpha."))))

		require.Len(t, heardBy(t, f.streams, addressee), 1, "the aircraft it was for still hears it")
		owed, err := hearings.Owed(t.Context(), "taxi-1")
		require.NoError(t, err)
		assert.Equal(t, []string{"reached"}, owed)
	})
	t.Run("another pilot's call", func(t *testing.T) {
		client := sharedRedis(t)
		hearings := redisstore.NewHearingStore(client)
		streams := &tap{Streams: redisstore.NewStreams(client), refused: gateway.EgressStream("missed")}
		calls, err := transmission.NewCalls(on, streams, transmission.CallsConfig{Consumer: "calls",
			Now: func() time.Time { return now }, Hearings: hearings}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		require.NoError(t, err)
		_, err = calls.Announce(t.Context(), addressee, "call-1", airtimeChannel, "Ottawa Ground, request taxi")
		require.NoError(t, err)
		owed, err := hearings.Owed(t.Context(), "call-1")
		require.NoError(t, err)
		assert.Equal(t, []string{"reached"}, owed)
	})
}

// unrecorded is a record of hearings nothing can be written to.
type unrecorded struct{ *redisstore.HearingStore }

func (u *unrecorded) Expect(context.Context, string, contract.FrequencyHz, channel.Site, []string, time.Duration) error {
	return errDown
}

// A hearing that could not be recorded is not waited on: an AI aircraft named
// one nobody owes, or one that is not there, would hold its place on the
// taxiway until it lapsed.
func TestAnAIAircraftIsNotGivenAHearingNobodyRecorded(t *testing.T) {
	const addressee = flight.SimulatedPrefix + "JZA450"
	now := time.Now().UTC().Truncate(time.Millisecond)
	f, _ := tapped(t, &aFrequency{records: []flight.Record{
		tunedIn(now, addressee, airtimeChannel), tunedIn(now, "real", airtimeChannel, wire.CapabilityHeardAck),
	}}, func(cfg *transmission.WorkerConfig) {
		cfg.Hearings = &unrecorded{HearingStore: redisstore.NewHearingStore(sharedRedis(t))}
	})
	require.NoError(t, f.worker.Process(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround),
		decided(t, "taxi-1", addressee, f.now, saying("taxi-1", "Jazz four fifty, taxi via Alpha."))))

	stream := gateway.EgressStream(addressee)
	require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, "egress-test"))
	sent, err := f.streams.ReadNew(t.Context(), stream, "egress-test", "reader", 8, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, sent, 1, "it is still told")
	var egress gateway.Egress
	require.NoError(t, json.Unmarshal(sent[0].Event.Payload, &egress))
	assert.Empty(t, egress.Hearing)
	overheard := heardBy(t, f.streams, "real")
	require.Len(t, overheard, 1, "and the pilot on the channel still hears it")
	assert.Empty(t, overheard[0].HeardID)
}

// unlisted is a frequency whose aircraft can be asked for by name only.
type unlisted struct{ *aFrequency }

func (u *unlisted) List(context.Context) ([]flight.Record, error) { return nil, errDown }

// Not knowing who else is on the channel costs the others the words, and never
// the aircraft they are for. An AI pilot told its call could not be announced
// can decide what to do about it.
func TestNotKnowingWhoElseIsListeningDoesNotSilenceAReply(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	on := &unlisted{aFrequency: &aFrequency{records: []flight.Record{
		tunedIn(now, airtimeFlight, airtimeChannel), tunedIn(now, "flight-b", airtimeChannel),
	}}}
	f, _ := tapped(t, on)
	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	assert.Equal(t, []string{"TEST123, taxi via Alpha."}, f.spoken())
	assert.Empty(t, heardBy(t, f.streams, "flight-b"))

	calls, err := transmission.NewCalls(on, f.streams, transmission.CallsConfig{Consumer: "calls",
		Now: func() time.Time { return now }}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	announced, err := calls.Announce(t.Context(), "ai:JZA450", "call-1", airtimeChannel, "Ottawa Ground, request taxi")
	require.ErrorIs(t, err, errDown)
	assert.Zero(t, announced)
}

// registry is a voice per station, or none that can be reached.
type registry struct {
	voices map[string]int
	err    error
}

func (r *registry) Voice(_ context.Context, _, station string, _ []int) (int, error) {
	return r.voices[station], r.err
}

// A voice registry that cannot be reached costs the voice and never the words,
// and a position one controller works as another speaks in that other's voice:
// it is one person.
func TestThePositionsVoiceIsItsControllers(t *testing.T) {
	voices := map[string]int{airtimeStation: 3, "CYOW_TWR": 5}
	host := func(_ context.Context, facility, station string) string {
		if facility == "CYOW" && station == airtimeStation {
			return "CYOW_TWR"
		}
		return ""
	}
	for name, tc := range map[string]struct {
		registry *registry
		hosts    transmission.Hosts
		want     int
	}{
		"its own":                   {&registry{voices: voices}, nil, 3},
		"worked by Tower":           {&registry{voices: voices}, host, 5},
		"no registry to be reached": {&registry{voices: voices, err: errDown}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := tapped(t, nil, func(cfg *transmission.WorkerConfig) { cfg.Voices, cfg.Hosts = tc.registry, tc.hosts })
			require.NoError(t, f.worker.Process(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround),
				decided(t, "taxi-1", airtimeFlight, f.now, saying("taxi-1", "TEST123, taxi via Alpha."))))
			sent := heardBy(t, f.streams, airtimeFlight)
			require.Len(t, sent, 1)
			assert.Equal(t, "TEST123, taxi via Alpha.", sent[0].Text)
			assert.Equal(t, tc.want, sent[0].Voice)
		})
	}
}

// Only a safety alert or emergency assistance tells the cockpit it may cut off
// what it is saying; anything else marked so would talk over a clearance.
func TestOnlyUrgentWordsMayCutOffWhatIsBeingSaid(t *testing.T) {
	f, _ := tapped(t, nil)
	f.decide("alert", contract.CategorySafetyAlert, "alert", f.now)
	f.decide("help", contract.CategoryEmergencyAssistance, "help", f.now)
	f.decide("taxi", contract.CategoryInstruction, "taxi", f.now)
	marked := map[string]string{}
	for _, reply := range heardBy(t, f.streams, airtimeFlight) {
		marked[reply.Text] = reply.Category
	}
	assert.Equal(t, map[string]string{
		"alert": wire.CategorySafetyAlert, "help": wire.CategoryEmergencyAssistance, "taxi": "",
	}, marked)
}
