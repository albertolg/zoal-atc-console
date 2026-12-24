package departure_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// vectoredAndReadBack is a departure checked in off a vector SID, its vector
// read back, and then saying next whatever the scenario has it say.
func vectoredAndReadBack(t *testing.T, airports contract.Airports, procedure, transition string, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return vectoredAndReadBackFiling(t, airports, nil, procedure, transition, next...)
}

// vectoredAndReadBackFiling is the same departure, with a filed plan behind it.
func vectoredAndReadBackFiling(t *testing.T, airports contract.Airports, plans contract.FlightPlans,
	procedure, transition string, next ...judgementStub) *scenario.Harness {
	t.Helper()
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = procedure
	board.strip.DepartureTransition = transition
	board.strip.Route = procedure + " TUKIR Q806 ILUSI TICAT1"
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "readback", Confidence: 0.95},
	}}
	model.turns = append(model.turns, next...)
	h := working(t, departure.Dependencies{
		Model: model, Airports: airports, Airspace: terminal(), Strips: board, Fixes: fixes(),
		Plans: plans,
	})
	_, err := h.Coordination(context.Background(), towerHandoff(map[string]string{"CYOW4": "07", "TEST5": "25"}[procedure]))
	require.NoError(t, err)
	h.World(out(2, 45, 1500))
	checked, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.Contains(t, checked.Transmission.Text, "vectors to")
	_, err = h.Pilot(context.Background(), "climb and maintain five thousand, fly heading, test one two three")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Vector.ReadBack)
	return h
}

// A vector ends with what comes next (FAA JO 7110.65 5-6-2). Out of Ottawa on
// CYOW4 the aircraft was told "fly heading three two zero, vectors to SELES"
// and then nothing: a vector that never ended. Clear of the field, it is
// "proceed direct", and the filed route is the pilot's again.
func TestAVectorEndsWithDirectToTheFixOnceClearOfTheField(t *testing.T) {
	h := vectoredAndReadBack(t, vectorsOnlySID(), "CYOW4", "")

	near, err := h.World(out(3, 230, 2500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if near.Transmission != nil {
		assert.NotContains(t, near.Transmission.Text, "proceed direct", "still close to the field")
	}

	result, err := h.World(out(8, 230, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct TUKIR, resume own navigation.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.True(t, state.Vector.Direct)

	again, err := h.World(out(10, 230, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "proceed direct", "said once")
	}
}

// A vector to the fix where a published departure continues ends with the
// procedure resumed.
func TestAVectorToAProceduresFixResumesTheProcedure(t *testing.T) {
	h := vectoredAndReadBack(t, legsSID(), "TEST5", "TUKIR")

	result, err := h.World(out(8, 230, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct ILUSI, resume the TEST five departure.", result.Transmission.Text)
}

// Handed on while still on a vector, the heading and the fix it was for go
// with the aircraft: the centre taking it owns turning it back (C54). Out of
// Toronto Center took AC21 on a heading of two seven zero and never knew.
func TestAVectorStillInForceGoesWithTheHandoff(t *testing.T) {
	h := vectoredAndReadBack(t, legsSID(), "TEST5", "TUKIR")

	result, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotEmpty(t, result.Coordination)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &payload))
	assert.EqualValues(t, 270, payload["headingDeg"])
	assert.Equal(t, "ILUSI", payload["toward"])
}

// filedThrough is a plan from Ottawa whose navlog lists TUKIR, then a point on
// the airway after it that the route string does not name, then ILUSI. The
// airway turns north at TUKIR, so an aircraft vectored west of the field is
// already beyond it.
func filedThrough(origin string) contract.FlightPlans {
	return filed(origin,
		contract.Fix{Ident: "MIDPT", LatitudeDeg: 45.7000, LongitudeDeg: -76.3167},
		contract.Fix{Ident: "ILUSI", LatitudeDeg: 46.2000, LongitudeDeg: -76.3000})
}

// filedOnward is the same plan carrying on south-west past TUKIR, away from
// the field.
func filedOnward() contract.FlightPlans {
	return filed("CYOW",
		contract.Fix{Ident: "MIDPT", LatitudeDeg: 44.4000, LongitudeDeg: -77.4000},
		contract.Fix{Ident: "ILUSI", LatitudeDeg: 43.9000, LongitudeDeg: -78.5000})
}

func filed(origin string, after ...contract.Fix) contract.FlightPlans {
	return contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{
			Origin: origin, Destination: "CYYZ", Route: "CYOW4 TUKIR Q806 ILUSI TICAT1",
			Fixes: append([]contract.Fix{{Ident: "TUKIR", LatitudeDeg: 44.9019, LongitudeDeg: -76.3167}}, after...),
		}, true, nil
	})
}

// Out of Haneda AC21 was turned for traffic short of BEKLA and flew past it
// on the heading (P43). A vector ends toward the next point on the route the
// aircraft has not passed: here the one after TUKIR, which only the navlog
// names.
func TestAVectorEndsTowardTheNextFixNotOnePassed(t *testing.T) {
	h := vectoredAndReadBackFiling(t, vectorsOnlySID(), filedThrough("CYOW"), "CYOW4", "")

	result, err := h.World(out(20, 290, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct MIDPT, resume own navigation.", result.Transmission.Text)
	assert.Equal(t, "MIDPT", departureState(t, h).Vector.Toward)
}

// Short of the fix it was turned for, the aircraft is still sent to it.
func TestAVectorShortOfItsFixStillEndsTowardIt(t *testing.T) {
	h := vectoredAndReadBackFiling(t, vectorsOnlySID(), filedOnward(), "CYOW4", "")

	result, err := h.World(out(8, 230, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct TUKIR, resume own navigation.", result.Transmission.Text)
}

// A plan filed from another field is another flight's route, and says nothing
// about which of this one's fixes are behind it.
func TestAPlanFromAnotherFieldIsNotThisRoute(t *testing.T) {
	h := vectoredAndReadBackFiling(t, vectorsOnlySID(), filedThrough("CYUL"), "CYOW4", "")

	result, err := h.World(out(20, 290, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "proceed direct TUKIR")
}
