package departure_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// oncoming is a DH8D four miles ahead, head-on, at an altitude.
func oncoming(view contract.WorldView, altitudeFt float64) contract.WorldView {
	own := view.Ownship
	meters := 4.0 * 1852
	view.Tracks = []contract.Track{{
		ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "DH8D",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(45*math.Pi/180)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(45*math.Pi/180)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: 225, GroundspeedKts: 220, Motion: contract.MotionMoving,
	}}
	return view
}

// behindAt is another departure, whose level a position assigned, two miles
// behind on the same track and faster: no turn moves an aircraft away from
// traffic overtaking it, so the resolution is a level.
func behindAt(view contract.WorldView, altitudeFt float64) contract.WorldView {
	own := view.Ownship
	meters := 2.0 * 1852
	view.Tracks = []contract.Track{{
		ID: "ac22", FlightID: "ac22", Class: contract.TrackParticipant, AircraftType: "A321",
		LatitudeDeg:   own.LatitudeDeg - meters*math.Cos(45*math.Pi/180)/111320,
		LongitudeDeg:  own.LongitudeDeg - meters*math.Sin(45*math.Pi/180)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: 45, GroundspeedKts: 300, Motion: contract.MotionMoving,
	}}
	return view
}

// A safety alert's level is for one encounter. Every role used to make it the
// aircraft's level for good: once the traffic had passed nobody gave back the
// level it had been climbing to, and the pilot sat at the resolution until
// they asked.
func TestTheLevelAnAlertReplacedIsGivenBackWhenTheTrafficHasPassed(t *testing.T) {
	h := separatedDeparture(t, bookWith("ac22", 6000),
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
		judgementStub{Intent: "readback", Confidence: 0.95},
	)
	h.World(out(6, 45, 5000))
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "climb eight thousand, test one two three")
	require.NoError(t, err)

	alert, err := h.World(behindAt(out(6, 45, 5000), 6000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	require.Contains(t, alert.Transmission.Text, "traffic alert")
	assert.NotContains(t, alert.Transmission.Text, "turn", "no turn moves it away from traffic behind")
	assert.Equal(t, 8000, departureState(t, h).WantedFt, "the level it was climbing to is owed")

	// The encounter closes on one report and the level comes back on the next.
	_, err = h.World(out(7, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	cleared, err := h.World(out(7, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, climb and maintain eight thousand.", cleared.Transmission.Text)
}

// A climbing aircraft whose level nobody assigned is projected as if it stopped
// where it is, which is a guess; a level is not built on it. Out of Miami two
// such departures had AC21 told four thousand, five thousand and four thousand
// again in a minute.
func TestNoLevelIsGivenAgainstTrafficWhoseLevelIsAGuess(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}})
	alert, err := h.World(behindAt(out(6, 45, 5000), 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	assert.Contains(t, alert.Transmission.Text, "traffic alert")
	assert.NotContains(t, alert.Transmission.Text, "maintain")
	assert.NotContains(t, alert.Transmission.Text, "turn")
}

// One alert per encounter, not one per aircraft per flight: once the encounter
// is over the same aircraft converging again is alerted on again.
func TestASecondEncounterWithTheSameAircraftIsAlertedAgain(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}})

	first, err := h.World(oncoming(out(6, 45, 5000), 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "traffic alert")

	_, err = h.World(out(7, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, departureState(t, h).AlertedTracks, "the encounter is over")
	// And the level it was at is given back.
	_, err = h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	again, err := h.World(oncoming(out(9, 45, 5000), 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "traffic alert")
}

// A turn an alert gave is one plan for one encounter: it stays while the
// traffic is still close, and ends with the aircraft given its navigation back
// once the traffic is past — not on the next report, and not with a second
// resolution in between.
func TestAnAlertTurnHoldsUntilTheTrafficIsPastThenEnds(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}},
		judgementStub{Intent: "readback", Confidence: 0.95})
	alert, err := h.World(oncoming(out(6, 45, 5000), 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	require.Contains(t, alert.Transmission.Text, "advise you turn right heading")
	_, err = h.Pilot(context.Background(), "turn right heading, test one two three")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Vector.ReadBack)

	// Still four miles off: the encounter is not over and nothing else is said
	// about it.
	near := oncoming(out(6, 45, 5000), 5000)
	near.Tracks[0].GroundTrackDeg = 0
	still, err := h.World(near).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if still.Transmission != nil {
		assert.NotContains(t, still.Transmission.Text, "traffic alert")
		assert.NotContains(t, still.Transmission.Text, "resume")
	}
	assert.NotEmpty(t, departureState(t, h).AlertedTracks)

	// Gone: the encounter closes, and then the turn ends.
	_, err = h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	ended, err := h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, ended.Transmission)
	assert.Contains(t, ended.Transmission.Text, "resume own navigation")
}
