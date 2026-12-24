package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// filedHigh is a transit cleared to ten thousand and filed for flight level
// three five zero.
func filedHigh() *stripBoard {
	return &stripBoard{strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYYZ", AltitudeFt: 10000, CruiseAltitudeFt: 35000,
	}}
}

func passingThroughUnder(t *testing.T, topFt float64, strips contract.Strips) *scenario.Harness {
	t.Helper()
	airspace, jurisdictions := ceilingAt(topFt)
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: strips, Airspace: airspace, Jurisdictions: jurisdictions,
	})
	h.World(out(5, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.Equal(t, "CYOW", approachState(t, h).Transit)
	return h
}

func levelAt(altitudeFt float64) contract.WorldView {
	view := out(8, 225, altitudeFt)
	view.Ownship.HeadingDeg = 45 // toward the field: nowhere near the side
	view.Ownship.GroundspeedKts = 100
	return view
}

// #1257: an aircraft passing through, level at ten thousand inside a terminal
// area that reaches flight level two four five, filed for three five zero, was
// held at ten thousand until it flew out of the side. A terminal controller
// climbs it to the top of its own sky and says who has the rest (FAA JO
// 7110.65 2-1-14, 5-4-5).
func TestATransitLevelBelowTheTopIsClimbedToIt(t *testing.T) {
	h := passingThroughUnder(t, 24500, filedHigh())

	result, err := h.World(levelAt(10000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Equal(t, "TEST123, climb and maintain flight level two four zero, expect higher from Montreal Center.",
		result.Transmission.Text)
	require.NotNil(t, approachState(t, h).Assigned)
	assert.Equal(t, 24000, approachState(t, h).Assigned.AltitudeFt)
}

// Still climbing to what it was given, it is left to get there.
func TestATransitStillClimbingToItsLevelIsLeftToIt(t *testing.T) {
	h := passingThroughUnder(t, 24500, filedHigh())

	result, err := h.World(levelAt(6000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, approachState(t, h).Assigned)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "climb")
	}
}

// Filed for a level inside this sky, it is climbed to that level and told
// nothing about anyone else.
func TestATransitFiledInsideThisSkyIsClimbedToItsCruise(t *testing.T) {
	board := filedHigh()
	board.strip.CruiseAltitudeFt = 16000
	h := passingThroughUnder(t, 24500, board)

	result, err := h.World(levelAt(10000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Equal(t, "TEST123, climb and maintain one six thousand.", result.Transmission.Text)
}

// At the top of this sky with further to go, it is the next controller's
// (A75), not climbed into somebody else's sky.
func TestATransitAtTheTopIsHandedOnNotClimbed(t *testing.T) {
	board := filedHigh()
	board.strip.AltitudeFt = 24000
	h := passingThroughUnder(t, 24500, board)

	result, err := h.World(levelAt(24000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Equal(t, "TEST123, contact Montreal Center one three two point four five.", result.Transmission.Text)
}
