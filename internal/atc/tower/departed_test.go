package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// lifted is the departure off the end of 25, climbing through 650 feet.
func lifted() contract.WorldView {
	view := at("threshold07", false)
	view.Ownship.AltitudeFtMSL = 650
	view.Ownship.GroundspeedKts = 160
	view.Ownship.AircraftType = "A339"
	return view
}

// lineUpBehindAHeavy is a departure lined up on 25 waiting for the wake of the
// A330 that just left, and a model that hears whatever it is told next.
func lineUpBehindAHeavy(t *testing.T, next judgementStub) (*scenario.Harness, *authority) {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		next,
	}}
	runways := newAuthority()
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: runways, Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
	})
	h.World(departedAhead(holdingAs("A339"), 2.5, "A339"))
	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
	return h, runways
}

// In the convoy replay AC23 was lined up behind a departing A330 and took off
// without a takeoff clearance. Climbing through 642 feet it said "128.175
// AC23", the model read a call, and Tower — which reads anything airborne on
// its frequency as an arrival — took the runway for a landing and said "AC23,
// runway two five, wind two six zero at one one, cleared to land." to an
// aircraft it had told to line up and wait a minute earlier.
//
// An aircraft this position is departing is not an arrival. Airborne, it is
// Departure's (FAA JO 7110.65 3-9-9): the runway goes back and the pilot is
// sent on.
func TestADepartureCallingAirborneIsNotClearedToLand(t *testing.T) {
	for name, next := range map[string]judgementStub{
		"a call":            {Intent: "contact", Confidence: 0.9},
		"an inbound report": {Intent: "inbound_report", Confidence: 0.9, Slots: map[string]string{"runway": "25"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := lineUpBehindAHeavy(t, next)
			h.World(lifted())

			result, err := h.Pilot(context.Background(), "one two eight one seven five, test one two three")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.NotContains(t, result.Transmission.Text, "cleared to land")
			assert.Contains(t, result.Transmission.Text, "contact Departure")

			state := towerState(t, h)
			assert.Nil(t, state.Clearance, "nothing of Tower's is still standing")
			assert.Equal(t, string(contract.RoleDeparture), state.HandedTo)
			_, held := runways.held("CYOW", "07/25")
			assert.False(t, held, "no runway held for a landing nobody is making")
		})
	}
}

// Nobody has to call for it: the next look at the aircraft finds it airborne
// and hands it on, as a departure cleared for takeoff would have been.
func TestADepartureSeenAirborneWhileLinedUpIsHandedToDeparture(t *testing.T) {
	h, _ := lineUpBehindAHeavy(t, judgementStub{Intent: "contact", Confidence: 0.9})
	h.World(lifted())

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Departure")
	assert.Equal(t, string(contract.RoleDeparture), towerState(t, h).HandedTo)
}
