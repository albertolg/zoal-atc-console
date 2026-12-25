package panel_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

var errDown = errors.New("redis down")

// failing is an event stream that will not take anything on the streams named,
// and remembers which entries were acknowledged.
type failing struct {
	*redisstore.Streams
	refused []string
	acked   []string
}

func (f *failing) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	for _, refused := range f.refused {
		if stream == refused {
			return "", errDown
		}
	}
	return f.Streams.Publish(ctx, stream, envelope)
}

func (f *failing) Ack(ctx context.Context, stream, group string, entryIDs ...string) error {
	f.acked = append(f.acked, entryIDs...)
	return f.Streams.Ack(ctx, stream, group, entryIDs...)
}

// noOrder is a turn order that cannot be reached.
type noOrder struct{}

func (*noOrder) Assign(context.Context, string, string) (uint64, error) { return 0, errDown }

// shelf is a plan store that fails where it is told to.
type shelf struct {
	*redisstore.FlightPlanStore
	unreadable, full bool
}

func (s *shelf) Get(ctx context.Context, flightID string) (flightplan.Plan, bool, error) {
	if s.unreadable {
		return flightplan.Plan{}, false, errDown
	}
	return s.FlightPlanStore.Get(ctx, flightID)
}

func (s *shelf) Save(ctx context.Context, plan flightplan.Plan) error {
	if s.full {
		return errDown
	}
	return s.FlightPlanStore.Save(ctx, plan)
}

// refuse rebuilds the facility's worker over a stream that refuses these.
func (f *facility) refuse(t *testing.T, cfg panel.WorkerConfig, order turn.Order, refused ...string) *failing {
	t.Helper()
	stream := &failing{Streams: f.streams, refused: refused}
	cfg.Consumer = "test"
	if order == nil {
		order = redisstore.NewTurnOrderStore(f.redis)
	}
	worker, err := panel.NewWorker(order, stream, cfg, quiet())
	require.NoError(t, err)
	f.worker = worker
	return stream
}

func (f *facility) onStream(t *testing.T, stream string) []event.Delivery {
	t.Helper()
	entries, err := f.streams.Tail(t.Context(), stream, 20)
	require.NoError(t, err)
	return entries
}

// A call the console could not take is refused. The cockpit starts saying the
// call aloud when the answer is "accepted", and nobody would ever reply.
func TestACallThatCouldNotBeTakenIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		action, payload, stream string
		order                   turn.Order
	}{
		"typed, with no place in line":   {panel.ActionSubmitText, `{"text":"request taxi"}`, "", &noOrder{}},
		"pressed, with no place in line": {panel.ActionPilotCall, `{"key":"taxi","sentence":"request taxi"}`, "", &noOrder{}},
		"typed":                          {panel.ActionSubmitText, `{"text":"request taxi"}`, turn.CompletedStream, nil},
		"pressed":                        {panel.ActionPilotCall, `{"key":"taxi","sentence":"request taxi"}`, turn.CompletedStream, nil},
		"asking for the menu":            {panel.ActionPilotMenu, `{}`, routing.MenuRequestStream, nil},
		"ending the session":             {panel.ActionEndFlightSession, `{}`, flight.SessionEndedStream, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFacility(t, panel.WorkerConfig{})
			f.refuse(t, panel.WorkerConfig{}, tc.order, tc.stream)
			answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: tc.action,
				Radio: radioOn(121900000), Payload: json.RawMessage(tc.payload)})
			assert.False(t, answer.OK)
			assert.Contains(t, answer.Error, "the console could not")
			assert.NotContains(t, answer.Error, errDown.Error(), "the pilot is not shown the console's plumbing")
			assert.Empty(t, f.onStream(t, turn.CompletedStream))
		})
	}
}

// What a page sent wrongly is refused with the reason, and never guessed at.
func TestARequestThatSaysNothingUsableIsRefused(t *testing.T) {
	long := strings.Repeat("a", panel.MaxTypedTurn+1)
	for name, tc := range map[string]struct{ action, payload, want string }{
		"blank words":             {panel.ActionSubmitText, `{"text":"  \n"}`, "nothing here to say"},
		"no payload at all":       {panel.ActionSubmitText, `null`, "nothing here to say"},
		"typed, malformed":        {panel.ActionSubmitText, `{"text":7}`, "payload"},
		"a key with no sentence":  {panel.ActionPilotCall, `{"key":"taxi"}`, "needs the key and the sentence"},
		"an endless sentence":     {panel.ActionPilotCall, `{"key":"taxi","sentence":"` + long + `"}`, "longer than a transmission"},
		"an endless key":          {panel.ActionPilotCall, `{"key":"` + long[:257] + `","sentence":"taxi"}`, "longer than a transmission"},
		"pressed, malformed":      {panel.ActionPilotCall, `[]`, "payload"},
		"menu, malformed":         {panel.ActionPilotMenu, `[]`, "payload"},
		"the record, malformed":   {panel.ActionCommLog, `{"limit":"all"}`, "payload"},
		"plan refresh, malformed": {panel.ActionRefreshFlightPlan, `{"pilotId":7}`, "payload"},
	} {
		t.Run(name, func(t *testing.T) {
			source := &filed{plan: aPlan()}
			f := newFacility(t, panel.WorkerConfig{Filed: source, Conversation: &chat{}})
			answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: tc.action, SimbriefID: "1",
				Radio: radioOn(121900000), Payload: json.RawMessage(tc.payload)})
			assert.False(t, answer.OK)
			assert.Contains(t, answer.Error, tc.want)
			assert.Empty(t, f.onStream(t, turn.CompletedStream), "no controller is asked anything")
			assert.Empty(t, f.onStream(t, routing.MenuRequestStream))
			assert.Empty(t, source.asked, "and nobody's plan is fetched")
		})
	}
}

// An answer that could not be sent leaves the request unacknowledged, so
// another console settles the panel's promise.
func TestARequestWhoseAnswerWasNotSentIsLeftForAnotherConsole(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	stream := f.refuse(t, panel.WorkerConfig{}, nil, gateway.EgressStream("flight-1"))
	request := gateway.PanelRequest{RequestID: 1, Action: panel.ActionSubscribe}
	request.FlightID = "flight-1"
	envelope, err := event.New("panel-1", event.TypePanelRequest, time.Now(), request)
	require.NoError(t, err)

	require.ErrorIs(t, f.worker.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}), errDown)
	assert.Empty(t, stream.acked)
	stream.refused = nil
	require.NoError(t, f.worker.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))
	assert.Equal(t, []string{"1-0"}, stream.acked)
}

// An entry no console can answer is acknowledged: left on the queue it would be
// handed out for ever, in front of the requests behind it.
func TestAnUnreadableRequestDoesNotHoldTheQueue(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	stream := f.refuse(t, panel.WorkerConfig{}, nil)
	for id, entry := range map[string]event.Envelope{
		"1-0": {ID: "a", Type: event.TypePluginTelemetry, SchemaVersion: event.SchemaVersionV1, Payload: json.RawMessage(`{}`)},
		"2-0": {ID: "b", Type: event.TypePanelRequest, SchemaVersion: event.SchemaVersionV1 + 1, Payload: json.RawMessage(`{"flight_id":"flight-1"}`)},
		"3-0": {ID: "c", Type: event.TypePanelRequest, SchemaVersion: event.SchemaVersionV1, Payload: json.RawMessage(`[]`)},
		"4-0": {ID: "d", Type: event.TypePanelRequest, SchemaVersion: event.SchemaVersionV1, Payload: json.RawMessage(`{"action":"submit_text"}`)},
	} {
		require.NoError(t, f.worker.Process(t.Context(), event.Delivery{EntryID: id, Event: entry}))
	}
	assert.ElementsMatch(t, []string{"1-0", "2-0", "3-0", "4-0"}, stream.acked)
	assert.Empty(t, f.onStream(t, gateway.EgressStream("flight-1")))
}

// A plan store that cannot be read is not a pilot who filed nothing.
func TestAPlanThatCannotBeReadIsNotNoPlan(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	f.refuse(t, panel.WorkerConfig{Plans: &shelf{FlightPlanStore: f.plans, unreadable: true}}, nil)
	answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionFlightPlan})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "could not be read")

	f.refuse(t, panel.WorkerConfig{}, nil)
	answer = f.ask(t, gateway.PanelRequest{RequestID: 2, Action: panel.ActionFlightPlan})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "not holding flight plans")
}

// A plan that was fetched and not saved is not announced as filed: the next
// thing Delivery reads is still the plan before.
func TestAPlanThatWasNotSavedIsNotAnnounced(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	f.refuse(t, panel.WorkerConfig{Filed: &filed{plan: aPlan()},
		Plans: &shelf{FlightPlanStore: f.plans, full: true}}, nil)
	answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "could not be filed")
	assert.Empty(t, notices(t, f))
}

// A plan with nowhere to go is refused and the cockpit told so, and the plan
// already filed stands.
func TestAPlanWithNoDestinationDoesNotReplaceTheOneFiled(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source})
	require.True(t, f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	source.plan.Destination = ""
	answer := f.ask(t, gateway.PanelRequest{RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "destination")

	told := notices(t, f)
	require.Len(t, told, 2)
	assert.Equal(t, panel.PlanFailedEvent, told[1].Event)
	stored, found, err := f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYYZ", stored.Destination)
}

// The session ends before the plan is saved. Where ending it failed, the old
// plan is still there for the retry to differ from, and the retry ends it.
func TestANewFlightThatCouldNotStartKeepsTheOldPlanForTheRetry(t *testing.T) {
	source := &filed{plan: aPlan()}
	cfg := panel.WorkerConfig{Filed: source, Flights: atTheGate()}
	f := newFacility(t, cfg)
	require.True(t, f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)

	source.plan = toMiami()
	cfg.Plans = f.plans
	stream := f.refuse(t, cfg, nil, flight.SessionEndedStream)
	refresh := gateway.PanelRequest{RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}
	assert.False(t, f.ask(t, refresh).OK)
	stored, _, err := f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.Equal(t, "CYYZ", stored.Destination)

	stream.refused = nil
	require.True(t, f.ask(t, refresh).OK)
	assert.Len(t, endedSessions(t, f), 1)
	stored, _, err = f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.Equal(t, "KMIA", stored.Destination)
}

// Every worker here reads its own stream, and stops without an error when the
// console does.
func TestTheWorkersAnswerWhatArrivesOnTheirStreams(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	pace := event.Pace{ReadBlock: 10 * time.Millisecond}
	worker, err := panel.NewWorker(redisstore.NewTurnOrderStore(f.redis), f.streams, panel.WorkerConfig{Consumer: "test", Pace: pace}, quiet())
	require.NoError(t, err)
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{Consumer: "test", Pace: pace}, quiet())
	require.NoError(t, err)
	flights := flight.New(redisstore.NewFlightStore(f.redis, 0), &heldBy{}, flight.FlightsConfig{})
	projector, err := panel.NewProjector(flights, f.streams, panel.ProjectorConfig{Consumer: "test", Pace: pace}, quiet())
	require.NoError(t, err)

	request := gateway.PanelRequest{RequestID: 1, Action: panel.ActionSubscribe}
	request.FlightID = "flight-asking"
	report := gateway.TelemetryReport{State: &wire.TelemetrySnapshot{COM1FreqMHz: 121.9}}
	report.FlightID = "flight-reporting"
	for _, tc := range []struct {
		name, stream, flight string
		kind                 event.Type
		payload              any
		run                  func(context.Context) error
		sends                int
	}{
		{"a panel request", gateway.PanelStream, "flight-asking", event.TypePanelRequest, request, worker.Run, 1},
		{"a position's menu", menuStream, "flight-1", event.TypeControllerMenu, aMenu(), carrier.Run, 1},
		{"a position report", gateway.TelemetryStream, "flight-reporting", event.TypePluginTelemetry, report, projector.Run, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			envelope, err := event.New("event-1", tc.kind, time.Now(), tc.payload)
			require.NoError(t, err)
			_, err = f.streams.Publish(t.Context(), tc.stream, envelope)
			require.NoError(t, err)

			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ended := make(chan error, 1)
			go func() { ended <- tc.run(ctx) }()
			require.Eventually(t, func() bool {
				sent, err := f.streams.Tail(t.Context(), gateway.EgressStream(tc.flight), 20)
				return err == nil && len(sent) == tc.sends
			}, 10*time.Second, 5*time.Millisecond)
			stop()
			assert.NoError(t, <-ended)
		})
	}
}

// A component missing what it cannot work without is refused when the console
// starts, not when the first pilot connects.
func TestAPanelComponentIsNotBuiltHalfConfigured(t *testing.T) {
	order, streams := &noOrder{}, &redisstore.Streams{}
	flights := flight.New(nil, nil, flight.FlightsConfig{})
	for name, build := range map[string]func() error{
		"a worker with no order": func() error {
			_, err := panel.NewWorker(nil, streams, panel.WorkerConfig{Consumer: "test"}, nil)
			return err
		},
		"a worker with no name": func() error {
			_, err := panel.NewWorker(order, streams, panel.WorkerConfig{Consumer: " "}, nil)
			return err
		},
		"a carrier with no stream": func() error {
			_, err := panel.NewMenuCarrier(nil, panel.MenuCarrierConfig{Consumer: "test"}, nil)
			return err
		},
		"a carrier with no name": func() error {
			_, err := panel.NewMenuCarrier(streams, panel.MenuCarrierConfig{}, nil)
			return err
		},
		"a projector with no flights": func() error {
			_, err := panel.NewProjector(nil, streams, panel.ProjectorConfig{Consumer: "test"}, nil)
			return err
		},
		"a projector with no name": func() error {
			_, err := panel.NewProjector(flights, streams, panel.ProjectorConfig{}, nil)
			return err
		},
	} {
		assert.Error(t, build(), name)
	}
}
