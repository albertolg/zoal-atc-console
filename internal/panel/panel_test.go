package panel_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func radioOn(hz contract.FrequencyHz) turn.RadioCapture {
	return turn.RadioCapture{
		TransmitCOM: 1, FrequencyHz: hz, ObservedAt: time.Now().UTC(), Certain: true,
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type facility struct {
	redis   *redisstore.Client
	streams *redisstore.Streams
	plans   *redisstore.FlightPlanStore
	worker  *panel.Worker
}

func newFacility(t *testing.T, cfg panel.WorkerConfig) *facility {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	streams := redisstore.NewStreams(client)
	plans := redisstore.NewFlightPlanStore(client, 0)
	if cfg.Plans == nil {
		cfg.Plans = plans
	}
	cfg.Consumer = "test"
	worker, err := panel.NewWorker(redisstore.NewTurnOrderStore(client), streams, cfg, quiet())
	require.NoError(t, err)
	return &facility{redis: client, streams: streams, plans: plans, worker: worker}
}

// ask runs one request through the worker and reads the answer off the flight's
// egress queue, which is the only road an answer takes.
func (f *facility) ask(t *testing.T, request gateway.PanelRequest) wire.GUIResponse {
	t.Helper()
	if request.FlightID == "" {
		request.FlightID = "flight-1"
	}
	if request.At.IsZero() {
		request.At = time.Now().UTC()
	}
	envelope, err := event.New(fmt.Sprintf("panel-%d", request.RequestID),
		event.TypePanelRequest, request.At, request)
	require.NoError(t, err)
	require.NoError(t, f.worker.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))

	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream(request.FlightID), 10)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the panel was never answered")

	var out gateway.Egress
	require.NoError(t, json.Unmarshal(entries[len(entries)-1].Event.Payload, &out))
	frame, err := wire.DecodeToAircraft(out.Frame)
	require.NoError(t, err)
	response, ok := frame.(*wire.GUIResponse)
	require.True(t, ok, "expected a gui_response, got %T", frame)
	return *response
}

// filed is a plan the pilot filed somewhere else.
type filed struct {
	plan  flightplan.Plan
	asked string
	err   error
}

func (f *filed) Fetch(_ context.Context, pilotID string) (flightplan.Plan, error) {
	f.asked = pilotID
	if f.err != nil {
		return flightplan.Plan{}, f.err
	}
	plan := f.plan
	plan.PilotID = pilotID
	return plan, nil
}

func aPlan() flightplan.Plan {
	return flightplan.Plan{
		Origin: "CYOW", Destination: "CYYZ", CruiseAltFt: 24000,
		AircraftICAO: "B738", Route: "DCT PLYMH V300 KEDAK",
		FiledAt: time.Now().UTC(), Source: "simbrief",
	}
}

// The pilot's own identity, not the console's. A facility has as many answers
// to "whose plan" as it has pilots connected, so a refresh with no ID means the
// one this aircraft arrived with.
func TestARefreshWithNoIDUsesTheOneTheAircraftArrivedWith(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan,
		SimbriefID: "998877",
	})
	require.True(t, answer.OK, answer.Error)
	assert.Equal(t, "998877", source.asked)
	assert.Contains(t, string(answer.Payload), `"hasPlan":true`)
	assert.Contains(t, string(answer.Payload), `"destination":"CYYZ"`)
	assert.Contains(t, string(answer.Payload), `"firstFix":"PLYMH"`)
}

// What the panel names wins over what the aircraft arrived with: a pilot
// correcting their ID in the settings box is telling the console something.
func TestAPilotCanNameADifferentIdentity(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "998877",
		Payload: json.RawMessage(`{"pilotId":"112233"}`),
	})
	require.True(t, answer.OK, answer.Error)
	assert.Equal(t, "112233", source.asked)
}

// A refreshed plan is filed, so the next thing to ask gets the same answer.
// That is the whole point: a controller reads it, not the panel.
func TestARefreshedPlanIsFiledForWhoeverAsksNext(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{plan: aPlan()}})

	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1",
	}).OK)

	stored, found, err := f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found, "the plan was fetched and not filed")
	assert.Equal(t, "CYYZ", stored.Destination)
	assert.Equal(t, "flight-1", stored.FlightID, "filed against the flight that asked, not the pilot ID")

	answer := f.ask(t, gateway.PanelRequest{RequestID: 2, Action: panel.ActionFlightPlan})
	require.True(t, answer.OK)
	assert.Contains(t, string(answer.Payload), `"destination":"CYYZ"`)
}

// No plan is a plan-shaped answer saying there is none, not an error. A pilot
// who has not filed today is the ordinary case.
func TestNoPlanIsAnAnswer(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionFlightPlan})
	require.True(t, answer.OK)
	assert.Contains(t, string(answer.Payload), `"hasPlan":false`)
}

// An aircraft that sent no SimBrief identity, from a panel that named none.
// Refused with the reason, because the pilot can fix this one themselves.
func TestWithNobodyToFetchForTheReasonReachesThePilot(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{plan: aPlan()}})

	answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionRefreshFlightPlan})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "SimBrief pilot ID")
}

// A console built without the fetch says so rather than answering emptily.
func TestAConsoleThatCannotFetchSaysSo(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1",
	})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "cannot fetch flight plans")
}

// Typed words become the same event a spoken turn does, with an ordinal from
// the same per-flight counter, so the two are released to a controller in the
// order the pilot produced them.
func TestTypedWordsBecomeATranscriptWithATurnOfItsOwn(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionSubmitText,
		Radio:   radioOn(121_800_000),
		Payload: json.RawMessage(`{"text":"ground, november one two three, ready to taxi"}`),
	})
	require.True(t, answer.OK, answer.Error)

	entries, err := f.streams.Tail(t.Context(), turn.CompletedStream, 5)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one turn, on the transcript stream every other turn uses")

	var completed turn.Completed
	require.NoError(t, json.Unmarshal(entries[0].Event.Payload, &completed))
	assert.Equal(t, turn.SourceTyped, completed.Source)
	assert.Equal(t, "ground, november one two three, ready to taxi", completed.Transcript.Text)
	assert.Equal(t, uint64(1), completed.Ordinal, "the same per-flight order a spoken turn takes")
	assert.Equal(t, "pilot", completed.Transcript.Provider)
	assert.InDelta(t, 1.0, completed.Transcript.Confidence, 0.001,
		"nothing transcribed these, so there is no transcription to doubt")
	assert.Equal(t, radioOn(121_800_000).FrequencyHz, completed.Radio.FrequencyHz,
		"the frequency they were on when they pressed send")
	assert.Empty(t, completed.AudioSHA256, "there is no recording to checksum")
	assert.Equal(t, completed.TurnID, entries[0].Event.CorrelationID,
		"a typed turn is its own trace, exactly as a spoken one is")
}

// A pilot who pastes a page into the box is not making a transmission. Refused
// with the limit rather than truncated: half a clearance request is worse than
// none.
func TestAPastedPageIsNotATransmission(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	long := make([]byte, panel.MaxTypedTurn+1)
	for i := range long {
		long[i] = 'a'
	}
	payload, err := json.Marshal(map[string]string{"text": string(long)})
	require.NoError(t, err)

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionSubmitText, Payload: payload,
	})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "at most")

	entries, err := f.streams.Tail(t.Context(), turn.CompletedStream, 5)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing reached a controller")
}

// Every request is answered, including one the console will not serve. A panel
// promise is settled by a response carrying its own id and by nothing else.
func TestEveryRequestIsAnsweredIncludingTheRefusedOnes(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	for id, action := range map[uint64]string{
		2: "traffic", 3: "facility_snapshot", 4: "flight_snapshot", 5: "debug_tail",
	} {
		answer := f.ask(t, gateway.PanelRequest{RequestID: id, Action: action})
		assert.Equal(t, id, answer.RequestID, "the id is what settles the promise")
		assert.False(t, answer.OK)
		assert.Contains(t, answer.Error, action, "named, so a pilot can report which tab is blank")
	}
}

// The subscribe is the panel asking for everything at once, and it settles on
// one answer. Refusing it — which is what treating its topics as action names
// did — leaves the page showing an unreachable console and deadening every
// control on it, however well the rest of this worker is running.
func TestSubscribingIsAnsweredOnceAndAffirmatively(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionSubscribe,
		Payload: json.RawMessage(`{"topics":["flight","facility"]}`),
	})
	require.True(t, answer.OK, "the panel was told the console is not there: %s", answer.Error)
	assert.Equal(t, uint64(1), answer.RequestID)
	assert.Contains(t, string(answer.Payload), panel.ActionCommLog)

	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 10)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "one subscribe, one answer: a second would settle nothing")
}

// The console half of the action contract.
//
// Its counterpart is actions.test.ts in the plugin repository, which pins the
// strings the panel will send. Both exist because a mismatch between them is
// silent: the console refuses an unknown action, the panel shows nothing
// happening, and nothing fails anywhere. They are meant to be diffed by eye.
func TestTheActionsThisConsoleAnswersAreTheOnesThePanelSends(t *testing.T) {
	answered := append([]string(nil), panel.Answered()...)
	sort.Strings(answered)
	assert.Equal(t, []string{
		"comm_log", "end_flight_session", "flight_plan", "pilot_call", "pilot_menu",
		"refresh_flight_plan", "submit_text",
	}, answered)
}

// The pilot's radio is the cockpit's. The panel's Tune button has the plugin
// write the COM dataref itself and answer at once, so tuning works while this
// console is unreachable and is never a request a console could refuse. A
// tune_radio arriving here means the plugin stopped answering it locally.
func TestTheRadioIsTheCockpitsToTune(t *testing.T) {
	assert.NotContains(t, panel.Answered(), "tune_radio")

	f := newFacility(t, panel.WorkerConfig{})
	answer := f.ask(t, gateway.PanelRequest{RequestID: 9, Action: "tune_radio"})
	assert.False(t, answer.OK, "tune_radio reached the console and was served")
}

// Two names that must never appear above. A pilot's SimBrief ID and how they
// want to be notified belong to the person in the cockpit: the plugin's config
// file already holds the ID and already sends it on the hello, so a copy here
// would be a second answer to a question that has one, and the two would drift
// the first time this pilot flew somewhere else. The plugin answers both
// locally, which also keeps them working while this console is unreachable.
func TestPreferencesAreNotThisConsolesToKeep(t *testing.T) {
	for _, theirs := range []string{"settings", "save_settings"} {
		assert.NotContains(t, panel.Answered(), theirs)

		f := newFacility(t, panel.WorkerConfig{})
		answer := f.ask(t, gateway.PanelRequest{RequestID: 9, Action: theirs})
		assert.False(t, answer.OK,
			"%s reached the console, which means the plugin stopped answering it locally", theirs)
	}
}
