package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival saying the runway back while its landing clearance waits for a
// readback is reading it back, even when the model judges it an opening call.
func TestALandingClearanceReadBackAsACallIsTheReadback(t *testing.T) {
	h, _, clearance := clearedToLand(t, judgementStub{
		Intent: "contact", Confidence: 0.85, Slots: map[string]string{"runway": "25"},
	})
	h.World(at("shortfinal25", false))

	result, err := h.Pilot(context.Background(), "CLNC, runway 25, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "not the clearance again")
	assert.Equal(t, "tower_readback_correct", result.NoActionReason)
	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, clearance.ID, state.Clearance.ID)
	assert.True(t, state.Clearance.ReadBack)
}

// besideTheRunway is the aircraft stopped on an exit this many metres north of
// the centreline of 07/25, abeam onrunway.
func besideTheRunway(meters float64) contract.WorldView {
	from, to := places["threshold25"], places["threshold07"]
	east := (to[1] - from[1]) * 111320 * math.Cos(from[0]*math.Pi/180)
	north := (to[0] - from[0]) * 111320
	length := math.Hypot(east, north)
	// Perpendicular to the runway, to its left as 25 is flown.
	perpEast, perpNorth := -north/length, east/length
	if perpNorth < 0 {
		perpEast, perpNorth = -perpEast, -perpNorth
	}
	on := places["onrunway"]
	world := at("onrunway", true)
	world.Ownship.LatitudeDeg = on[0] + perpNorth*meters/111320
	world.Ownship.LongitudeDeg = on[1] + perpEast*meters/(111320*math.Cos(on[0]*math.Pi/180))
	world.Ownship.GroundspeedKts = 0
	return world
}

// An arrival stopped off the pavement but short of vacatedMeters is waiting to
// be told where to go, and is sent to Ground.
func TestAnArrivalStoppedOffThePavementGoesToGround(t *testing.T) {
	h, runways, _ := clearedToLand(t)
	_, err := h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	rolling := besideTheRunway(73)
	rolling.Ownship.GroundspeedKts = 25
	still, err := h.World(rolling).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_arrival_still_on_the_runway", still.NoActionReason, "still turning off")

	result, err := h.World(besideTheRunway(73)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)

	// The handoff names the position the pilot was told to call.
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleGround, result.Coordination[0].To)
	assert.Equal(t, "CYOW_GND", result.Coordination[0].StationID)
}

// Asking for Ground after landing is answered with Ground.
func TestAskingForGroundAfterLandingGetsGround(t *testing.T) {
	h, _, _ := clearedToLand(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})

	result, err := h.World(besideTheRunway(30)).Pilot(context.Background(), "request frequency change to ground")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
}

// Already sent to Ground and asking for it: the handoff again, not "stand by".
func TestAFrequencyChangeRequestAfterTheHandoffIsTheHandoffAgain(t *testing.T) {
	h, _, _ := clearedToLand(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})
	handed, err := h.World(besideTheRunway(200)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Ground")

	result, err := h.Pilot(context.Background(), "tower, test one two three, request frequency change to ground")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ground")
}
