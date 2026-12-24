package routing_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const (
	ottawaGround = contract.FrequencyHz(121900000)
	ottawaTower  = contract.FrequencyHz(118800000)
	unicom       = contract.FrequencyHz(122800000)
)

// said is when every turn here was finished.
var said = time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)

// pilots is who is flying, and may be unreadable for a while.
type pilots struct {
	mu      sync.Mutex
	records map[string]flight.Record
	fail    error
}

func (p *pilots) Get(_ context.Context, id string) (flight.Record, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	record, found := p.records[id]
	return record, found, p.fail
}

func (p *pilots) failing(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail = err
}

// pictures is one picture wherever it is asked about.
type pictures struct {
	picture surveillance.Picture
	fail    error
}

func (p *pictures) Picture(context.Context, string) (surveillance.Picture, bool, error) {
	return p.picture, p.fail == nil, p.fail
}

// assigning is one routing worker over a real store, on a clock the test moves.
type assigning struct {
	t       *testing.T
	streams *redisstore.Streams
	pilots  *pilots
	worker  *routing.Worker

	mu  sync.Mutex
	now time.Time
}

func (a *assigning) clock() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now
}

func (a *assigning) wait(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = a.now.Add(d)
}

func ottawaRecord(id string) flight.Record {
	return flight.Record{
		ID: id, Callsign: "ACA101", AirportID: "CYOW", ActiveFrequencyHz: ottawaTower, TurnsCaptured: 3,
		Capabilities: []string{wire.CapabilityDatalink}, ObservedAt: said,
		Ownship: contract.AircraftState{LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, OnGround: true},
	}
}

func assign(t *testing.T, d *routing.Directory, world surveillance.PictureSource, cfg routing.WorkerConfig) *assigning {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	a := &assigning{t: t, streams: redisstore.NewStreams(client), now: said,
		pilots: &pilots{records: map[string]flight.Record{"flight-a": ottawaRecord("flight-a")}}}
	cfg.Consumer, cfg.Now = "console-a", a.clock
	cfg.ReadBlock = 5 * time.Millisecond
	a.worker, err = routing.NewWorker(d, redisstore.NewSequencerStore(client), a.pilots, world, a.streams, cfg,
		slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NoError(t, a.streams.EnsureGroup(t.Context(), turn.CompletedStream, routing.ConsumerGroup))
	return a
}

func atOttawa(t *testing.T) *assigning {
	t.Helper()
	return assign(t, directory(t, canada()), nil, routing.WorkerConfig{})
}

// spoken is one transcribed turn on a channel.
func spoken(ordinal uint64, channel contract.FrequencyHz, words string) turn.Completed {
	return turn.Completed{
		TurnID: "turn-" + words, Source: turn.SourceAircraft, FlightID: "flight-a", Ordinal: ordinal,
		Radio:       turn.RadioCapture{FrequencyHz: channel, ObservedAt: said, Certain: true},
		Transcript:  turn.Transcript{Text: words, Confidence: 0.9, Provider: "aircraft", Model: "whisper"},
		CompletedAt: said,
	}
}

func silent(ordinal uint64) turn.Completed {
	completed := spoken(ordinal, ottawaGround, "silence")
	completed.Transcript.Text, completed.Transcript.NoSpeech = "", true
	return completed
}

func (a *assigning) publish(completed turn.Completed) {
	a.t.Helper()
	envelope, err := turn.NewCompletedEnvelope(completed)
	require.NoError(a.t, err)
	_, err = a.streams.Publish(a.t.Context(), turn.CompletedStream, envelope)
	require.NoError(a.t, err)
}

// deliver is the next entries of the transcript stream, as a pass reads them.
func (a *assigning) deliver() []event.Delivery {
	a.t.Helper()
	deliveries, err := a.streams.ReadNew(a.t.Context(), turn.CompletedStream, routing.ConsumerGroup, "console-a", 32, -1)
	require.NoError(a.t, err)
	return deliveries
}

// hear publishes one turn and has the worker process it.
func (a *assigning) hear(completed turn.Completed) {
	a.t.Helper()
	a.publish(completed)
	for _, delivery := range a.deliver() {
		require.NoError(a.t, a.worker.Process(a.t.Context(), delivery))
	}
}

// unacknowledged is how many transcripts another console would take over.
func (a *assigning) unacknowledged() int {
	a.t.Helper()
	stale, err := a.streams.ClaimStale(a.t.Context(), turn.CompletedStream, routing.ConsumerGroup, "console-b", 0, 32)
	require.NoError(a.t, err)
	return len(stale)
}

func (a *assigning) tail(stream string) []event.Envelope {
	a.t.Helper()
	deliveries, err := a.streams.Tail(a.t.Context(), stream, 32)
	require.NoError(a.t, err)
	envelopes := make([]event.Envelope, 0, len(deliveries))
	for _, delivery := range deliveries {
		envelopes = append(envelopes, delivery.Event)
	}
	return envelopes
}

// inputs is what a role's controllers have been given about a real pilot, in
// stream order.
func (a *assigning) inputs(role contract.Role) []contract.Input {
	a.t.Helper()
	var inputs []contract.Input
	for _, envelope := range a.tail(atcruntime.ControllerPilotStream(role)) {
		input, ok := event.Read[contract.Input](envelope, event.TypeControllerInput)
		require.True(a.t, ok)
		inputs = append(inputs, input)
	}
	return inputs
}

func (a *assigning) heard(role contract.Role) []string {
	a.t.Helper()
	words := []string{}
	for _, input := range a.inputs(role) {
		words = append(words, input.Transcript.Text)
	}
	return words
}

// run starts the worker's own loop, and checks that it ends cleanly.
func (a *assigning) run() {
	a.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.worker.Run(ctx) }()
	a.t.Cleanup(func() {
		cancel()
		assert.NoError(a.t, <-done, "a console shutting down is not a failure")
	})
}

func (a *assigning) eventually(what string, happened func() bool) {
	a.t.Helper()
	require.Eventually(a.t, happened, 5*time.Second, 5*time.Millisecond, what)
}

func TestARoutingWorkerNeedsItsPorts(t *testing.T) {
	d, whole := directory(t, canada()), routing.WorkerConfig{Consumer: "console-a"}
	a := atOttawa(t)
	sequencer := redisstore.NewSequencerStore(nil)
	for name, build := range map[string]func() (*routing.Worker, error){
		"no directory": func() (*routing.Worker, error) {
			return routing.NewWorker(nil, sequencer, a.pilots, nil, a.streams, whole, nil)
		},
		"no sequencer": func() (*routing.Worker, error) {
			return routing.NewWorker(d, nil, a.pilots, nil, a.streams, whole, nil)
		},
		"no flights": func() (*routing.Worker, error) {
			return routing.NewWorker(d, sequencer, nil, nil, a.streams, whole, nil)
		},
		"no stream": func() (*routing.Worker, error) {
			return routing.NewWorker(d, sequencer, a.pilots, nil, nil, whole, nil)
		},
		"no consumer name": func() (*routing.Worker, error) {
			return routing.NewWorker(d, sequencer, a.pilots, nil, a.streams, routing.WorkerConfig{Consumer: " "}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := build()
			assert.Error(t, err)
		})
	}
}

// The pilot keyed up on Ground and had tuned Tower by the time the words were
// ready. They said it to Ground.
func TestATranscriptGoesToTheChannelItWasSaidOn(t *testing.T) {
	a := atOttawa(t)
	a.hear(spoken(1, ottawaGround, "ready to taxi"))

	assert.Empty(t, a.inputs(contract.RoleTower))
	inputs := a.inputs(contract.RoleGround)
	require.Len(t, inputs, 1)
	input := inputs[0]
	assert.Equal(t, contract.InputPilotTranscript, input.Kind)
	assert.Equal(t, "CYOW_GND", input.Station.ID)
	assert.Equal(t, ottawaGround, input.Flight.ActiveFrequencyHz, "the channel at the button, not the one tuned now")
	assert.Equal(t, "ACA101", input.Flight.Callsign)
	assert.Equal(t, uint64(3), input.Flight.TurnsCaptured)
	assert.True(t, input.Flight.Datalink)
	assert.True(t, input.World.Ownship.OnGround)
	assert.Equal(t, "ready to taxi", input.Transcript.Text)
	assert.Equal(t, uint64(1), input.Transcript.Ordinal)
	assert.False(t, input.Transcript.Typed)
	assert.Nil(t, input.Transcript.Selection)

	envelope := a.tail(atcruntime.ControllerPilotStream(contract.RoleGround))[0]
	assert.Equal(t, "turn-ready to taxi:transcript", envelope.ID, "derived from the turn, so a repeat is deduplicated")
	assert.Equal(t, "turn-ready to taxi", envelope.CorrelationID)
	assert.Equal(t, "turn-ready to taxi:stt-completed", envelope.CausationID)
	assert.Zero(t, a.unacknowledged())
}

// An aircraft the console flies waits on its own stream, so a real pilot never
// waits behind it.
func TestAnAIAircraftsCallIsNotPutInFrontOfPilots(t *testing.T) {
	a := atOttawa(t)
	a.pilots.records["ai:one"] = ottawaRecord("ai:one")
	completed := spoken(1, ottawaGround, "ready to taxi")
	completed.FlightID = "ai:one"
	a.hear(completed)
	assert.Empty(t, a.inputs(contract.RoleGround))
	assert.Len(t, a.tail(atcruntime.ControllerInputStream(contract.RoleGround)), 1)
}

func TestTurnsTranscribedOutOfOrderAreAssignedInTheOrderSpoken(t *testing.T) {
	a := atOttawa(t)
	a.hear(spoken(3, ottawaGround, "third"))
	a.hear(spoken(2, ottawaGround, "second"))
	assert.Empty(t, a.heard(contract.RoleGround), "both wait for what was said first")
	a.hear(spoken(1, ottawaGround, "first"))
	assert.Equal(t, []string{"first", "second", "third"}, a.heard(contract.RoleGround))
}

// A turn nobody is to hear still has its place in the order: the one behind it
// must not wait for it.
func TestATurnNobodyIsToHearDoesNotHoldUpTheNext(t *testing.T) {
	for name, first := range map[string]turn.Completed{
		"silence":                       silent(1),
		"a channel nobody staffs":       spoken(1, unicom, "traffic in the area"),
		"a channel the radio never set": spoken(1, 0, "hello"),
	} {
		t.Run(name, func(t *testing.T) {
			a := atOttawa(t)
			a.hear(first)
			a.hear(spoken(2, ottawaGround, "ready to taxi"))
			assert.Equal(t, []string{"ready to taxi"}, a.heard(contract.RoleGround))
			assert.Empty(t, a.tail(routing.DeadLetterStream), "ordinary, not a failure")
			assert.Zero(t, a.unacknowledged())
		})
	}
}

// At-least-once delivery hands the same transcript over twice. The controller
// hears the pilot once.
func TestATranscriptDeliveredTwiceIsAssignedOnce(t *testing.T) {
	a := atOttawa(t)
	a.hear(spoken(1, ottawaGround, "ready to taxi"))
	a.hear(spoken(1, ottawaGround, "ready to taxi"))
	assert.Equal(t, []string{"ready to taxi"}, a.heard(contract.RoleGround))
}

// A store that did not answer costs the pilot a wait and never the words: the
// transcript stays unacknowledged, and whoever takes it over assigns it.
func TestATranscriptThatCouldNotBeAssignedIsKept(t *testing.T) {
	a := atOttawa(t)
	down := errors.New("redis is down")
	a.pilots.failing(down)
	a.publish(spoken(1, ottawaGround, "ready to taxi"))
	deliveries := a.deliver()
	require.Len(t, deliveries, 1)
	require.ErrorIs(t, a.worker.Process(t.Context(), deliveries[0]), down)
	assert.Empty(t, a.heard(contract.RoleGround))
	assert.Empty(t, a.tail(routing.DeadLetterStream), "a failure that passes is not a dead letter")
	assert.Equal(t, 1, a.unacknowledged())

	a.pilots.failing(nil)
	a.wait(time.Minute)
	require.NoError(t, a.worker.Process(t.Context(), deliveries[0]))
	assert.Equal(t, []string{"ready to taxi"}, a.heard(contract.RoleGround))
	assert.Zero(t, a.unacknowledged())
}

// What can never be routed is set aside with why, and does not come back.
func TestAMessageThatCanNeverBeRoutedIsSetAside(t *testing.T) {
	valid, err := turn.NewCompletedEnvelope(spoken(1, ottawaGround, "ready to taxi"))
	require.NoError(t, err)
	for name, one := range map[string]struct {
		change func(*event.Envelope)
		reason string
	}{
		"another event":         {func(e *event.Envelope) { e.Type = event.TypePluginTelemetry }, "event type"},
		"a newer schema":        {func(e *event.Envelope) { e.SchemaVersion = 2 }, "newer console"},
		"a payload of no shape": {func(e *event.Envelope) { e.Payload = json.RawMessage(`{"ordinal":"one"}`) }, "decode completed turn"},
		"a turn with no place":  {func(e *event.Envelope) { e.Payload = json.RawMessage(`{"turn_id":"t","flight_id":"f"}`) }, "ordinal"},
	} {
		t.Run(name, func(t *testing.T) {
			a := atOttawa(t)
			envelope := valid
			one.change(&envelope)
			_, err := a.streams.Publish(t.Context(), turn.CompletedStream, envelope)
			require.NoError(t, err)
			deliveries := a.deliver()
			require.Len(t, deliveries, 1)
			require.NoError(t, a.worker.Process(t.Context(), deliveries[0]))

			dead := a.tail(routing.DeadLetterStream)
			require.Len(t, dead, 1)
			letter, ok := event.Read[atcruntime.DeadLetter](dead[0], event.TypeDeadLetter)
			require.True(t, ok)
			assert.Contains(t, letter.Reason, one.reason)
			assert.Equal(t, deliveries[0].EntryID, letter.EntryID)
			assert.Equal(t, envelope.ID, letter.EventID)
			assert.Equal(t, envelope.ID, dead[0].CausationID)
			assert.Empty(t, a.heard(contract.RoleGround))
			assert.Zero(t, a.unacknowledged())
		})
	}
}

// An envelope with neither an ID nor a time is still evidence, named by the
// entry it arrived in.
func TestAnUnidentifiedMessageIsSetAsideUnderItsEntry(t *testing.T) {
	a := atOttawa(t)
	require.NoError(t, a.worker.Process(t.Context(), event.Delivery{EntryID: "5-0"}))
	dead := a.tail(routing.DeadLetterStream)
	require.Len(t, dead, 1)
	assert.Equal(t, "entry-5-0:routing-dead-letter", dead[0].ID)
	assert.True(t, dead[0].OccurredAt.Equal(said))
}

// The traffic is every other aircraft: the pilot's own track is not theirs to
// be told about. A picture that cannot be read costs the traffic and not the
// call.
func TestAControllerIsGivenTheTrafficAroundTheCall(t *testing.T) {
	track := func(id string) surveillance.Track {
		return surveillance.Track{Track: contract.Track{ID: surveillance.TrackID(id), FlightID: id}, LastSeen: said}
	}
	picture := surveillance.Picture{ObservedAt: said, Tracks: []surveillance.Track{track("flight-a"), track("flight-b")}}

	a := assign(t, directory(t, canada()), &pictures{picture: picture}, routing.WorkerConfig{})
	a.hear(spoken(1, ottawaGround, "ready to taxi"))
	inputs := a.inputs(contract.RoleGround)
	require.Len(t, inputs, 1)
	require.Len(t, inputs[0].World.Tracks, 1)
	assert.Equal(t, "flight-b", inputs[0].World.Tracks[0].FlightID)

	blind := assign(t, directory(t, canada()), &pictures{fail: errors.New("redis is down")}, routing.WorkerConfig{})
	blind.hear(spoken(1, ottawaGround, "ready to taxi"))
	inputs = blind.inputs(contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Empty(t, inputs[0].World.Tracks)
	assert.InDelta(t, 45.3225, inputs[0].World.Ownship.LatitudeDeg, 1e-9)
}

// combined is Ottawa publishing no Ground, so its tower works ground control.
func combined(t *testing.T) *routing.Directory {
	t.Helper()
	return directory(t, dataset(navdata.PublishedStation{
		Airport: "CYOW", Role: contract.RoleTower, FrequencyHz: ottawaTower, Name: "TWR"}))
}

// A button is the role's that drew it, and reaches it with its key. The same
// words typed on that channel are the tower's, with no key at all.
func TestAPressedCallCarriesItsKeyToTheRoleThatDrewIt(t *testing.T) {
	a := assign(t, combined(t), nil, routing.WorkerConfig{})
	pressed := spoken(1, ottawaTower, "request taxi")
	pressed.Source, pressed.Selection, pressed.SelectionRole = turn.SourceMenu, "taxi_out", string(contract.RoleGround)
	pressed.Transcript.Datalink = true
	a.hear(pressed)
	typed := spoken(2, ottawaTower, "ready for departure")
	typed.Source = turn.SourceTyped
	a.hear(typed)

	ground := a.inputs(contract.RoleGround)
	require.Len(t, ground, 1)
	require.NotNil(t, ground[0].Transcript.Selection)
	assert.Equal(t, "taxi_out", ground[0].Transcript.Selection.Key)
	assert.True(t, ground[0].Transcript.Datalink)
	assert.False(t, ground[0].Transcript.Typed)

	tower := a.inputs(contract.RoleTower)
	require.Len(t, tower, 1)
	assert.Equal(t, "ready for departure", tower[0].Transcript.Text)
	assert.Nil(t, tower[0].Transcript.Selection)
	assert.True(t, tower[0].Transcript.Typed)
}

// A turn refused outright will never be transcribed. The one behind it is
// assigned at once, on a clock that never moves, and the refusal stays where
// an operator reads it.
func TestATurnRefusedOutrightDoesNotHoldUpTheNext(t *testing.T) {
	a := atOttawa(t)
	a.publish(spoken(2, ottawaGround, "ready to taxi"))
	for id, refused := range map[string]turn.DeadLetter{
		"names nobody": {Reason: "undecodable"},
		"names a turn": {Reason: "no audio", FlightID: "flight-a", Ordinal: 1},
	} {
		envelope, err := event.New(id, event.TypeDeadLetter, said, refused)
		require.NoError(t, err)
		_, err = a.streams.Publish(t.Context(), turn.DeadLetterStream, envelope)
		require.NoError(t, err)
	}
	a.run()
	a.eventually("the turn behind the refused one is assigned", func() bool {
		return len(a.heard(contract.RoleGround)) == 1
	})
	assert.Len(t, a.tail(turn.DeadLetterStream), 2)
}

// A turn lost without a word blocks the next only so long.
func TestALostTurnIsGivenUpOnAfterTheTolerance(t *testing.T) {
	a := atOttawa(t)
	a.hear(spoken(2, ottawaGround, "ready to taxi"))
	a.wait(routing.DefaultGapTolerance - time.Second)
	a.run()

	// The sweep is the last step of a pass, after the menu requests, so by the
	// second answer the first sweep has been and gone.
	a.askMenu("request-1", ottawaGround)
	a.eventually("the loop is going round", func() bool { return len(a.menusWanted(contract.RoleGround)) == 1 })
	a.askMenu("request-2", ottawaGround)
	a.eventually("the loop has gone round", func() bool { return len(a.menusWanted(contract.RoleGround)) == 2 })
	assert.Empty(t, a.transcripts(contract.RoleGround), "not before its time")

	a.wait(10 * time.Second)
	a.eventually("the turn behind the lost one is assigned", func() bool {
		return len(a.transcripts(contract.RoleGround)) == 1
	})
}

func (a *assigning) ofKind(role contract.Role, kind contract.InputKind) []contract.Input {
	a.t.Helper()
	var matching []contract.Input
	for _, input := range a.inputs(role) {
		if input.Kind == kind {
			matching = append(matching, input)
		}
	}
	return matching
}

func (a *assigning) menusWanted(role contract.Role) []contract.Input {
	a.t.Helper()
	return a.ofKind(role, contract.InputMenuWanted)
}

func (a *assigning) transcripts(role contract.Role) []contract.Input {
	a.t.Helper()
	return a.ofKind(role, contract.InputPilotTranscript)
}

func (a *assigning) askMenu(id string, channel contract.FrequencyHz) {
	a.t.Helper()
	envelope, err := routing.NewMenuRequest(routing.MenuRequest{
		FlightID: "flight-a", RequestID: id, Radio: turn.RadioCapture{FrequencyHz: channel}, At: said})
	require.NoError(a.t, err)
	_, err = a.streams.Publish(a.t.Context(), routing.MenuRequestStream, envelope)
	require.NoError(a.t, err)
}

// On a channel two roles share the pilot sees what each would take, so each is
// asked. Requests nobody can answer are passed over and do not stop it.
func TestEveryRoleOnTheChannelIsAskedForItsMenu(t *testing.T) {
	a := assign(t, combined(t), nil, routing.WorkerConfig{})
	a.askMenu("no-radio", 0)
	a.askMenu("nobody-there", unicom)
	a.askMenu("request-1", ottawaTower)
	a.run()
	a.eventually("both roles are asked", func() bool {
		return len(a.menusWanted(contract.RoleTower)) > 0 && len(a.menusWanted(contract.RoleGround)) > 0
	})
	for _, role := range []contract.Role{contract.RoleTower, contract.RoleGround} {
		wanted := a.menusWanted(role)
		require.Len(t, wanted, 1)
		assert.Equal(t, "request-1:menu:"+string(role), wanted[0].EventID)
		assert.Equal(t, role, wanted[0].Station.Role)
		assert.Equal(t, ottawaTower, wanted[0].Flight.ActiveFrequencyHz)
		assert.Equal(t, "ACA101", wanted[0].Flight.Callsign)
		assert.True(t, wanted[0].OccurredAt.Equal(said))
		assert.Equal(t, "request-1", a.tail(atcruntime.ControllerPilotStream(role))[0].CorrelationID)
	}
}

// A menu is asked for again by the cockpit. One that could not be answered must
// not stop the loop that assigns what pilots say.
func TestAMenuRequestThatFailsDoesNotStopTheTranscripts(t *testing.T) {
	a := atOttawa(t)
	a.pilots.failing(errors.New("redis is down"))
	a.askMenu("request-1", ottawaGround)
	a.run()
	a.eventually("the failed request is let go", func() bool {
		stats, err := a.streams.Stats(t.Context(), routing.MenuRequestStream)
		return err == nil && len(stats) == 1 && len(stats[0].Groups) == 1 &&
			stats[0].Groups[0].Lag == 0 && stats[0].Groups[0].Pending == 0
	})
	a.pilots.failing(nil)
	a.publish(spoken(1, ottawaGround, "ready to taxi"))
	a.eventually("the transcript is assigned", func() bool { return len(a.transcripts(contract.RoleGround)) == 1 })
	assert.Empty(t, a.menusWanted(contract.RoleGround))
}

func TestAMenuRequestNamesItsFlightAndItself(t *testing.T) {
	for _, request := range []routing.MenuRequest{
		{RequestID: "request-1", At: said}, {FlightID: "flight-a", At: said}, {FlightID: " ", RequestID: " ", At: said},
		{FlightID: "flight-a", RequestID: "request-1"},
	} {
		_, err := routing.NewMenuRequest(request)
		assert.Error(t, err, strings.TrimSpace(request.FlightID+" "+request.RequestID))
	}
	envelope, err := routing.NewMenuRequest(routing.MenuRequest{FlightID: "flight-a", RequestID: "request-1", At: said})
	require.NoError(t, err)
	assert.Equal(t, event.TypeMenuRequested, envelope.Type)
	assert.Equal(t, "flight-a", envelope.FlightID)
	assert.Equal(t, "request-1", envelope.CorrelationID)
}
