package tower_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const mayday = "ai:mayday"

// heldForMayday is a departure at the hold line of 25 that had its takeoff clearance
// taken back for an aircraft in distress.
func heldForMayday(t *testing.T, next ...judgementStub) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways, _ := clearedForTakeoff(t, next...)
	payload, err := json.Marshal(map[string]string{"runway": "07/25", "callsign": "ACA21", "distress": mayday})
	require.NoError(t, err)
	held, err := h.World(withMayday(5, course25)).Coordination(t.Context(), contract.CoordinationEvent{
		Kind: "tower.emergency_traffic", From: contract.RoleTower, To: contract.RoleTower, Payload: payload,
	})
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "cancel takeoff clearance, hold position")
	return h, runways
}

// withMayday is the departure at the line, and the aircraft in distress this far out on
// the final to 25.
func withMayday(miles, trackDeg float64) contract.WorldView {
	view, there := at("holdshort25", true), alongRunway25(-miles*1852)
	view.Tracks = []contract.Track{{
		ID: "participant:" + mayday, FlightID: mayday, Callsign: "ACA21", AircraftType: "A320", Class: contract.TrackParticipant,
		LatitudeDeg: there[0], LongitudeDeg: there[1], AltitudeFtMSL: 374 + miles*318,
		GroundTrackDeg: trackDeg, GroundspeedKts: 140, Motion: contract.MotionMoving,
	}}
	return view
}

func TestADepartureHeldForAMaydayIsClearedAgainWhenItHasLanded(t *testing.T) {
	h, runways := heldForMayday(t)
	for _, miles := range []float64{9, 4, 1} {
		assert.Nil(t, reportAfter(t, h.World(withMayday(miles, course25)), 30*time.Second).Transmission, "%v miles out", miles)
	}

	// Down, and still on the runway.
	stopped := withMayday(-0.5, course25)
	stopped.Tracks[0].OnGround, stopped.Tracks[0].GroundspeedKts, stopped.Tracks[0].Motion = true, 0, contract.MotionOf(0)
	assert.Nil(t, reportAfter(t, h.World(stopped), 30*time.Second).Transmission)

	clear := with(at("holdshort25", true), 400, 10, course25)
	clear.Tracks[0].FlightID = mayday
	again := reportAfter(t, h.World(clear), 30*time.Second)
	require.NotNil(t, again.Transmission, "without a call")
	assert.Contains(t, again.Transmission.Text, "runway two five, wind two five zero at eight, cleared for takeoff")
	assert.NotContains(t, again.Transmission.Text, "line up")
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
	assert.Nil(t, towerState(t, h).GaveWay)
}

func TestADepartureIsClearedAgainWhenTheMaydayHasLeftForAnotherField(t *testing.T) {
	h, _ := heldForMayday(t)
	away := course25 - 180
	assert.Nil(t, reportAfter(t, h.World(withMayday(8, away)), 30*time.Second).Transmission, "near, it may come back")
	assert.Nil(t, reportAfter(t, h.World(withMayday(20, course25)), 30*time.Second).Transmission, "far, and coming")
	again := reportAfter(t, h.World(withMayday(20, away)), 30*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cleared for takeoff")
}

// It may have lost its transponder on the final.
func TestTheRunwayIsKeptForAMaydayThatIsNoLongerSeen(t *testing.T) {
	h, _ := heldForMayday(t)
	h.World(at("holdshort25", true))
	assert.Nil(t, reportAfter(t, h, 2*time.Minute).Transmission)
	assert.Nil(t, reportAfter(t, h, 7*time.Minute).Transmission)
	again := reportAfter(t, h, 2*time.Minute)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cleared for takeoff")
}

// Asked before then, Tower says why, and does not clear it in front of the mayday.
func TestADepartureAskingWhileTheMaydayIsInboundIsHeld(t *testing.T) {
	h, _ := heldForMayday(t, judgementStub{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}})
	asked, err := h.World(withMayday(9.5, course25)).Pilot(t.Context(), "tower, test one two three, ready for departure runway two five")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, "TEST123, hold position, emergency traffic on final.", asked.Transmission.Text)
	assert.Nil(t, towerState(t, h).Clearance)
}
