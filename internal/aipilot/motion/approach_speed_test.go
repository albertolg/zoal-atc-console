package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// onFinal is an arrival established on runway25's final, nm out, on the path
// at kts, cleared for the approach and to land.
func onFinal(t *testing.T, nm, kts float64) *Flight {
	t.Helper()
	path := NewFinal(final25)
	start := Destination(final25.Threshold, 70, nm)
	f := Airborne(State{Position: start, AltitudeFt: path.PathAltitudeFt(start), HeadingDeg: 250, GroundspeedKts: kts}, a320)
	f.Approach(runway25)
	f.now.LandingCleared = true
	return f
}

// speedAt flies f until it is within nm of the threshold and says how fast
// it is going there.
func speedAt(t *testing.T, f *Flight, nm float64) float64 {
	t.Helper()
	advance(f, 1200, func(f *Flight) bool { return DistanceNM(f.State.Position, runway25.Threshold) <= nm })
	require.LessOrEqual(t, DistanceNM(f.State.Position, runway25.Threshold), nm+0.1, "reached %.1f nm", nm)
	return f.State.GroundspeedKts
}

// Into the field SWA2428 was told "maintain one seven zero knots until five
// mile final" with its approach clearance, and was at a hundred and forty
// long before five miles: the final flew the approach speed from the moment
// it began, whatever had been assigned with it.
func TestTheSpeedAssignedWithTheApproachIsHeldToFiveMiles(t *testing.T) {
	f := onFinal(t, 15, 210)
	f.Speed(170) // after the clearance, as Obey reads "cleared ILS ..., maintain 170 until five mile final"
	assert.InDelta(t, 170, speedAt(t, f, 10), 1)
	assert.InDelta(t, 170, speedAt(t, f, 5.2), 1, "still 170 just outside five miles")
	assert.InDelta(t, a320.ApproachKts, speedAt(t, f, 3), 3, "slowed to land inside five miles")
	advance(f, 600, func(f *Flight) bool { return f.Phase != PhaseFinal })
	assert.Equal(t, PhaseRollout, f.Phase, "and landed")
}

// With no speed assigned an arrival slows down the final as a crew
// configures, not to the landing speed at the clearance twenty miles out.
func TestWithNoSpeedAssignedTheFinalSlowsAsItComesIn(t *testing.T) {
	f := onFinal(t, 20, 250)
	at12 := speedAt(t, f, 12)
	assert.InDelta(t, a320.ApproachKts+40, at12, 5, "about forty knots over twelve miles out")
	at6 := speedAt(t, f, 6)
	assert.InDelta(t, a320.ApproachKts+20, at6, 5, "about twenty over at the final approach fix")
	assert.InDelta(t, a320.ApproachKts, speedAt(t, f, 3), 2, "the approach speed by a thousand feet")
}

// An approach clearance cancels a speed assigned before it (5-7-1): the
// aircraft slows on its own schedule rather than holding it.
func TestTheApproachClearanceCancelsAnEarlierSpeed(t *testing.T) {
	path := NewFinal(final25)
	start := Destination(final25.Threshold, 70, 15)
	f := Airborne(State{Position: start, AltitudeFt: path.PathAltitudeFt(start), HeadingDeg: 250, GroundspeedKts: 210}, a320)
	f.Speed(210)
	f.Approach(runway25)
	assert.Less(t, speedAt(t, f, 8), 200.0)
}

// A crew on final does not speed up to its schedule.
func TestTheFinalNeverSpeedsUp(t *testing.T) {
	f := onFinal(t, 15, 150)
	assert.LessOrEqual(t, speedAt(t, f, 10), 150.0)
}

// On a short runway it brakes harder rather than leave the end.
func TestAShortRunwayIsBrakedOnHarder(t *testing.T) {
	short := cyyz05
	short.LengthM = 1700
	f := &Flight{State: State{Position: short.Threshold, HeadingDeg: short.CourseDeg, GroundspeedKts: 140,
		AltitudeFt: 541, OnGround: true}, Perf: a320, Phase: PhaseRollout, now: Progress{Runway: short}}
	advance(f, 180, func(f *Flight) bool { return f.Phase != PhaseRollout })
	rolled := DistanceNM(short.Threshold, f.State.Position) * MetresPerNM
	assert.Less(t, rolled, short.LengthM-RolloutStopMarginM+50, "slowed with runway left")
}
