package panel_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// where is the flight projection: the aircraft on the ground or in the air,
// seen a moment ago.
type where struct{ record flight.Record }

func (w *where) Get(context.Context, string) (flight.Record, bool, error) {
	return w.record, w.record.ID != "", nil
}

func atTheGate() *where {
	return &where{flight.Record{ID: "flight-1", ObservedAt: time.Now().UTC(),
		Ownship: contract.AircraftState{OnGround: true}}}
}

func inTheAir() *where {
	return &where{flight.Record{ID: "flight-1", ObservedAt: time.Now().UTC(),
		Ownship: contract.AircraftState{AltitudeFtMSL: 35000}}}
}

func toMiami() flightplan.Plan {
	plan := aPlan()
	plan.Origin, plan.Destination, plan.Route = "CYUL", "KMIA", "DCT FAWNS DCT BUGSY"
	plan.FiledAt = time.Now().UTC().Add(time.Second)
	return plan
}

func endedSessions(t *testing.T, f *facility) []flight.SessionEnded {
	t.Helper()
	entries, err := f.streams.Tail(t.Context(), flight.SessionEndedStream, 10)
	require.NoError(t, err)
	var out []flight.SessionEnded
	for _, entry := range entries {
		var ended flight.SessionEnded
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &ended))
		out = append(out, ended)
	}
	return out
}

// On 22 October the pilot loaded LOWW's plan and then KMIA's at the CYUL gate,
// and every position still held the flight before. A different plan fetched on
// the ground is a new flight, and the session ends as if "new flight" had been
// pressed.
func TestADifferentPlanOnTheGroundStartsANewFlight(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source, Flights: atTheGate()})
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	assert.Empty(t, endedSessions(t, f), "the first plan ends nothing")

	source.plan = toMiami()
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	ended := endedSessions(t, f)
	require.Len(t, ended, 1)
	assert.Equal(t, "new_flight_plan", ended[0].Reason)

	stored, _, err := f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.Equal(t, "KMIA", stored.Destination, "and the new plan is filed")
}

// Fetching the same plan again is the panel opening twice, not a new flight.
func TestTheSamePlanAgainIsTheSameFlight(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{plan: aPlan()}, Flights: atTheGate()})
	for id := uint64(1); id <= 2; id++ {
		require.True(t, f.ask(t, gateway.PanelRequest{
			RequestID: id, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	}
	assert.Empty(t, endedSessions(t, f))
}

// A plan refiled in the air is a reroute or a diversion. The positions working
// the aircraft keep everything; the plan is still filed.
func TestADifferentPlanInTheAirEndsNothing(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source, Flights: inTheAir()})
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	source.plan = toMiami()
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)

	assert.Empty(t, endedSessions(t, f))
	stored, _, err := f.plans.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.Equal(t, "KMIA", stored.Destination)
}

// An aircraft whose position is stale or unknown is not known to be on the
// ground, and nothing is ended on a guess.
func TestAnAircraftNotRecentlySeenIsNotKnownToBeOnTheGround(t *testing.T) {
	stale := atTheGate()
	stale.record.ObservedAt = time.Now().UTC().Add(-time.Hour)
	for _, flights := range []*where{stale, {}} {
		source := &filed{plan: aPlan()}
		f := newFacility(t, panel.WorkerConfig{Filed: source, Flights: flights})
		require.True(t, f.ask(t, gateway.PanelRequest{
			RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
		source.plan = toMiami()
		require.True(t, f.ask(t, gateway.PanelRequest{
			RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
		assert.Empty(t, endedSessions(t, f))
	}
}
