package ground_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// facing is an aircraft on the ground at a place, pointing the way one place
// lies from another, with an A339 some metres along its heading.
func facing(place, from, to [2]float64, speedKts, meters float64) contract.WorldView {
	east := (to[1] - from[1]) * 111320 * math.Cos(place[0]*math.Pi/180)
	north := (to[0] - from[0]) * 111320
	length := math.Hypot(east, north)
	return contract.WorldView{
		Ownship: contract.AircraftState{
			LatitudeDeg: place[0], LongitudeDeg: place[1], OnGround: true,
			HeadingDeg:     math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360),
			GroundspeedKts: speedKts,
		},
		Tracks: []contract.Track{{
			ID: "ac23", Class: contract.TrackParticipant, AircraftType: "A339", OnGround: true,
			LatitudeDeg:  place[0] + north/length*meters/111320,
			LongitudeDeg: place[1] + east/length*meters/(111320*math.Cos(place[0]*math.Pi/180)),
			Motion:       contract.MotionMoving,
		}},
	}
}

// along is the aircraft at taxiway node a2, pointing toward the hold for 14, at
// fifteen knots when moving, with another aircraft on the ground some metres
// along its heading: ahead when positive, behind when negative.
func along(t *testing.T, meters float64, moving bool) contract.WorldView {
	t.Helper()
	speed := 0.0
	if moving {
		speed = 15
	}
	return facing(places["a2"], places["a2"], places["hold14"], speed, meters)
}

// taxiing is an aircraft on its way to runway 25, whose later calls get these
// judgements.
func taxiing(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h := complexGround(t, taxiingToTwoFive(next...))
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)
	return h
}

// An aircraft close behind traffic and closing is stopped, and told to go on
// once there is room.
func TestATaxiingAircraftIsStoppedBehindTrafficAndSentOnWithRoom(t *testing.T) {
	h := heldForSpacing(t)

	waiting, err := h.World(along(t, 150, false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if waiting.Transmission != nil {
		assert.NotContains(t, waiting.Transmission.Text, "continue", "not room enough yet")
	}

	going := clearForLongEnough(t, h, along(t, 300, false))
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

// Traffic behind is the other aircraft's to avoid, and an aircraft standing
// still is not closing on anything.
func TestSpacingIsAboutWhatIsAheadOfAMovingAircraft(t *testing.T) {
	h := taxiing(t)
	behind, err := h.World(along(t, -60, true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if behind.Transmission != nil {
		assert.NotContains(t, behind.Transmission.Text, "hold position")
	}

	standing, err := h.World(along(t, 80, false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if standing.Transmission != nil {
		assert.NotContains(t, standing.Transmission.Text, "hold position")
	}
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

// ahead is the aircraft arrived at one place from another, standing, with
// traffic on the ground that many metres further on.
func ahead(from, at string, meters float64) contract.WorldView {
	return facing(places[at], places[from], places[at], 0, meters)
}

// Once Tower has accepted the aircraft its taxi is over, so Ground does not end
// a spacing hold with "continue taxi".
func TestGroundSaysNothingAboutSpacingOnceTowerHasTheAircraft(t *testing.T) {
	h := heldForSpacing(t)

	// At the runway, with the A339 a hundred metres in front, past the hold
	// line and off the route: sent on, and offered to Tower.
	for range 2 {
		_, err := h.World(ahead("a4", "hold25", 100)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	require.Contains(t, sent.Transmission.Text, "contact Tower")

	// The A339 has gone.
	gone := ahead("a4", "hold25", 100)
	gone.Tracks = nil
	after, err := h.World(gone).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, after.Transmission, "Tower's aircraft now")
}

// heldForSpacing is a taxiing aircraft stopped behind traffic, which has heard
// so, and whose later calls get these judgements.
func heldForSpacing(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h := taxiing(t, next...)
	heard(t, h, toldToHold(t, h))
	return h
}

// toldToHold stops a taxiing aircraft behind traffic, and is the transmission
// that does. Nothing has said yet whether the pilot heard it.
func toldToHold(t *testing.T, h *scenario.Harness) string {
	t.Helper()
	held, err := h.World(along(t, 80, true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Equal(t, "TEST123, hold position, A339 ahead.", held.Transmission.Text)
	require.Equal(t, "ac23", groundState(t, h).SpacingHeld)
	return held.Transmission.ID
}

// heard is the cockpit reporting that a transmission has played.
func heard(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	result, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Delivered: true})
	require.NoError(t, err)
	require.Nil(t, result.Transmission)
}

// A spacing hold read back needs no answer, even when the words are damaged.
func TestASpacingHoldReadBackIsAnsweredWithSilence(t *testing.T) {
	h := heldForSpacing(t, judgementStub{Intent: "readback", Confidence: 0.9})

	result, err := h.Pilot(context.Background(), "hope position, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_spacing_hold_read_back", result.NoActionReason)
}

// Once a spacing hold is read back it is no longer owed, so its readback button
// leaves the menu.
func TestASpacingHoldReadBackLeavesTheMenu(t *testing.T) {
	h := heldForSpacing(t, judgementStub{Intent: "readback", Confidence: 0.9})

	result, err := h.Pilot(context.Background(), "hold position, test one two three")
	require.NoError(t, err)
	require.Equal(t, "ground_spacing_hold_read_back", result.NoActionReason)

	_, owed := h.ReadbackKey(context.Background())
	assert.False(t, owed, "a hold read back is not offered to read back again")
}

// A target that has stopped reporting, and does not say since when, is not
// traffic ahead, so the hold ends.
func TestAHoldForTrafficThatHasGoneEnds(t *testing.T) {
	h := heldForSpacing(t)

	gone := along(t, 80, false)
	gone.Tracks[0].Class = contract.TrackStaleParticipant
	going := clearForLongEnough(t, h, gone)
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
}

// An aircraft standing beside the lane, at a gate or off the route, is not in
// the way of one taxiing past it.
func TestTrafficBesideTheRouteDoesNotStopATaxi(t *testing.T) {
	h := taxiing(t)
	world := along(t, 80, true)
	own := world.Ownship
	right := (own.HeadingDeg + 90) * math.Pi / 180
	world.Tracks[0].LatitudeDeg += 60 * math.Cos(right) / 111320
	world.Tracks[0].LongitudeDeg += 60 * math.Sin(right) / (111320 * math.Cos(own.LatitudeDeg*math.Pi/180))
	world.Tracks[0].Motion = contract.MotionStopped
	passing, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if passing.Transmission != nil {
		assert.NotContains(t, passing.Transmission.Text, "hold position")
	}
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

// At a simulated Denver "continue taxi" was not heard. Ground had ended the hold when
// it said so, and the aircraft stood there with a queue behind it.
func TestContinueTaxiThatWasNotHeardIsSaidAgain(t *testing.T) {
	h := heldForSpacing(t)
	going := clearForLongEnough(t, h, along(t, 300, false))
	require.NotNil(t, going.Transmission)
	require.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)

	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: going.Transmission.ID, Reason: "not listening"})
	require.NoError(t, err)
	require.Equal(t, "ac23", groundState(t, h).SpacingHeld, "still held")

	again, err := h.World(along(t, 300, false)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", again.Transmission.Text)

	_, err = h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: again.Transmission.ID, Delivered: true})
	require.NoError(t, err)
	assert.Empty(t, groundState(t, h).SpacingHeld)
}
