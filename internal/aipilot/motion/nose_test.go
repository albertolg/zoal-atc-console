package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b77w is the long aircraft of these tests: its nose gear is 28 metres ahead of
// where it reports itself.
func b77w(t *testing.T) Performance {
	t.Helper()
	perf := PerformanceOf("B77W")
	require.InDelta(t, 102.4*0.3048*0.9, perf.Size.NoseGearAheadM, 0.01, "nine tenths of its published wheelbase")
	return perf
}

// alongM is how far along the way from one place to another a third is.
func alongM(from, to, p Point) float64 { return AlongTrackNM(from, to, p) * MetresPerNM }

// An aircraft parked on a stand has its nose gear on the stand's point, and is
// itself that far back from it: drawn at the point, a 777 stood 28 metres into
// the terminal.
func TestAnAircraftOnAStandHasItsNoseGearOnTheStandsPoint(t *testing.T) {
	stand := At(43.68, -79.61)
	f := OnStand(stand, 40, 569, b77w(t))
	assert.Equal(t, PhaseParked, f.Phase)
	assert.InDelta(t, f.Perf.Size.NoseGearAheadM, DistanceNM(stand, f.State.Position)*MetresPerNM, 0.01)
	assert.InDelta(t, 220, BearingDeg(stand, f.State.Position), 0.01, "behind the point, the way its tail points")
	assert.Less(t, DistanceNM(stand, NoseGear(f.State, f.Perf))*MetresPerNM, 0.01)

	unknown := OnStand(stand, 40, 569, PerformanceOf("ZZZZ"))
	assert.Equal(t, stand, unknown.State.Position, "a type with no published wheelbase stands on the point")
}

// A taxi stops with the nose short of the hold line, not the aircraft's own
// position at it: that put the nose of a 777 a wheelbase over the line.
func TestATaxiStopsWithItsNoseGearShortOfTheHoldLine(t *testing.T) {
	start := At(45.32, -75.66)
	hold, end := metres(start, 90, 300), metres(start, 90, 500)
	f := Parked(start, 90, 374, b77w(t))
	f.Taxi([]Point{end}, []Point{hold})
	for range 240 {
		f.Advance(0.5)
	}
	require.True(t, f.Holding())
	require.Zero(t, f.State.GroundspeedKts)
	nose := alongM(start, end, NoseGear(f.State, f.Perf))
	assert.Less(t, nose, 300.0, "the nose gear is not over the line")
	assert.Greater(t, nose, 300-HoldShortStopM, "and stopped at it")
	assert.InDelta(t, nose-f.Perf.Size.NoseGearAheadM, alongM(start, end, f.State.Position), 0.01,
		"the aircraft itself is its nose gear's distance further back")

	f.Release()
	for range 240 {
		f.Advance(0.5)
	}
	assert.Equal(t, PhaseStopped, f.Phase, "released, it goes on to the end")
}

// A taxi to a stand ends with the nose gear at the stand's point, and the
// aircraft short of it by that much.
func TestATaxiToAStandEndsWithItsNoseGearThere(t *testing.T) {
	start := At(45.32, -75.66)
	stand := metres(start, 0, 300)
	f := Parked(start, 0, 374, b77w(t))
	f.Taxi([]Point{stand}, nil)
	for range 240 {
		f.Advance(0.5)
	}
	require.Equal(t, PhaseStopped, f.Phase)
	require.Zero(t, f.State.GroundspeedKts)
	nose := alongM(start, stand, NoseGear(f.State, f.Perf))
	assert.InDelta(t, 300, nose, 2, "braked from where the nose gear came within PointReachedM of it")
	assert.InDelta(t, 300-f.Perf.Size.NoseGearAheadM, alongM(start, stand, f.State.Position), 2,
		"the aircraft itself stops that much short of the point")
}

// A push begins where the aircraft stands, back from the stand's point its
// route begins at: it never rolls forward to that point first, and it never
// goes any way but tail first.
func TestAPushbackStartsFromWhereTheAircraftStands(t *testing.T) {
	stand := At(43.68, -79.61)
	// The lead-in's first point is 20 metres back, under the aircraft already.
	under, joint := metres(stand, 180, 20), metres(stand, 180, 80)
	f := OnStand(stand, 0, 569, b77w(t))
	began := f.State.Position
	f.Pushback([]Point{stand, under, joint}, 90)
	require.Equal(t, PhasePushback, f.Phase)

	back := 0.0
	for i := 0; i < 900 && f.Phase == PhasePushback; i++ {
		f.Advance(0.5)
		if f.Phase != PhasePushback {
			break
		}
		gone := alongM(began, joint, f.State.Position)
		assert.GreaterOrEqual(t, gone, back-0.01, "never forward again")
		back = max(back, gone)
		assert.Less(t, abs(AngleDiff(0, f.State.HeadingDeg)), 120.0, "nor turned round at the gate")
	}
	require.Equal(t, PhaseStopped, f.Phase, "the push ends")
	assert.InDelta(t, 90, f.State.HeadingDeg, 0.01, "facing the way it will taxi")
	assert.Less(t, abs(CrossTrackNM(joint, metres(joint, 270, 100), f.State.Position)*MetresPerNM), 0.5,
		"on the taxiway's line")
}

// Where the nose gear is changes where an aircraft stops and nothing about how
// it turns: through a corner a 777 is, step for step, where it would be with
// its nose gear counted at its own position.
func TestTheNoseGearChangesNoTurn(t *testing.T) {
	start := At(45.32, -75.66)
	corner := metres(start, 90, 300)
	end := metres(corner, 0, 600)
	long := b77w(t)
	short := long
	short.Size.NoseGearAheadM = 0
	with, without := Parked(start, 90, 374, long), Parked(start, 90, 374, short)
	with.Taxi([]Point{corner, end}, nil)
	without.Taxi([]Point{corner, end}, nil)

	turned := false
	for range 600 {
		with.Advance(0.5)
		without.Advance(0.5)
		if DistanceNM(without.State.Position, end)*MetresPerNM < 150 {
			break
		}
		require.Equal(t, without.State, with.State)
		turned = turned || abs(AngleDiff(0, with.State.HeadingDeg)) < 1
	}
	require.True(t, turned, "it went round the corner")
}
