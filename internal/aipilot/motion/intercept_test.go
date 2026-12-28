package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// cleveland24L and gtlke6 are the departure SKW5010, UAL609 and UAL1008 flew
// from Cleveland (GTLKE6 off 24L, cycle 2612, 8.6 degrees west): 238 magnetic
// until the 270 course to CNWAY.
var (
	cleveland24L = Runway{Ident: "24L", Threshold: At(41.41532, -81.84205), CourseDeg: 229.9, ElevationFt: 791}
	cnway        = At(41.355802778, -82.165791667)
	gtlke6       = []Leg{
		{Path: "VI", CourseDeg: 229.4},
		{Path: "CF", Fix: cnway, HasFix: true, CourseDeg: 261.4, AltitudeFt: 6000, AltitudeRule: "-"},
		{Path: "TF", Fix: At(41.282097222, -82.462919444), HasFix: true, AltitudeFt: 9000, AltitudeRule: "+"},
		{Path: "TF", Fix: At(41.276844444, -82.637236111), HasFix: true, AltitudeFt: 14000, AltitudeRule: "-"},
		{Path: "TF", Fix: At(41.309327778, -82.986013889), HasFix: true},
	}
)

// clevelandField is Cleveland as the recorded departures saw it.
type clevelandField struct{ field }

func (*clevelandField) Runway(string, string) (Runway, bool)           { return cleveland24L, true }
func (*clevelandField) Procedure(string, string, string) ([]Leg, bool) { return gtlke6, true }

// skw5010 is SKW5010 where it was recorded two seconds after lift-off.
func skw5010(t *testing.T) *Flight {
	t.Helper()
	f := Airborne(State{Position: At(41.402816, -81.861822), AltitudeFt: 825, HeadingDeg: 229.9, GroundspeedKts: 147.9}, a320)
	f.Altitude(8000)
	f.Fly(gtlke6)
	return f
}

func TestADepartureTurnsOffItsHeadingOntoTheCourseOfItsSID(t *testing.T) {
	f := skw5010(t)
	line := Destination(cnway, 261.4+180, 30)
	turned, worst := false, 0.0
	advance(f, 900, func(f *Flight) bool {
		if AngleDiff(229.4, f.State.HeadingDeg) > 1 {
			turned = true
		}
		if turned {
			// South of the course is left of it: through it, as it comes from
			// the north.
			worst = min(worst, CrossTrackNM(line, cnway, f.State.Position))
		}
		return DistanceNM(f.State.Position, cnway) <= FixPassedNM
	})
	assert.LessOrEqual(t, DistanceNM(f.State.Position, cnway), FixPassedNM)
	assert.Greater(t, worst, -0.1, "no overshoot")
	assert.InDelta(t, 261.4, f.State.HeadingDeg, 3)
	last := gtlke6[len(gtlke6)-1].Fix
	advance(f, 1200, func(f *Flight) bool { return DistanceNM(f.State.Position, last) <= FixPassedNM })
	assert.LessOrEqual(t, DistanceNM(f.State.Position, last), FixPassedNM, "and on along the SID")
}

func TestTheWholeDepartureFromTheRunway(t *testing.T) {
	f := Parked(Destination(cleveland24L.Threshold, 320, 0.1), 140, 791, a320)
	eight := contract.FeetOf(8000)
	places := &clevelandField{}
	f.Obey([]contract.Element{{Kind: contract.ElementClearedAsFiled, Fix: "KORD", Procedure: "GTLKE6", Altitude: &eight}}, "KCLE", places)
	f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "24L")}, "KCLE", places)
	advance(f, 1500, func(f *Flight) bool { return DistanceNM(f.State.Position, cnway) <= FixPassedNM })
	assert.LessOrEqual(t, DistanceNM(f.State.Position, cnway), FixPassedNM)
}

func TestAnAssignedHeadingWinsOverTheIntercept(t *testing.T) {
	f := skw5010(t)
	f.Heading(200)
	advance(f, 900, nil)
	assert.InDelta(t, 200, f.State.HeadingDeg, 0.1)
}

func TestAnInterceptFliesOnTheSame(t *testing.T) {
	f := skw5010(t)
	advance(f, 10, nil)
	require.Equal(t, SteererIntercept, f.Snapshot().Steerer.Kind)
	fliesOnTheSame(t, f, 600, nil)
}

func TestAnInterceptEndsWithoutOvershoot(t *testing.T) {
	fix := At(45, -75)
	line := Destination(fix, 180, CourseLineNM) // northbound to the fix
	for _, kts := range []float64{180, 250, 420} {
		// How far off the course each begins: room for the turn, and near enough
		// to meet it before the fix.
		for angle, off := range map[float64]float64{10: 2, 30: 5, 60: 5, 90: 12, 120: 12} {
			s := State{Position: Destination(Destination(fix, 180, 20), 270, off), AltitudeFt: 10000, HeadingDeg: angle, GroundspeedKts: kts}
			g := NewLeg(Leg{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 360}, s.Position)
			vi := newIntercept(Leg{Path: "VI", CourseDeg: angle}, []Leg{{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 360}})
			s, done := fly(t, vi, s, 1200)
			require.True(t, done, "%v kt at %v degrees", kts, angle)
			require.Less(t, CrossTrackNM(line, fix, s.Position), 0.0, "turning before the course")
			worst := -9.0
			for range 1200 {
				steer := g.Steer(s)
				if steer.Done {
					break
				}
				s = Step(s, Steering(Targets{AltitudeFt: 10000, HasAltitude: true}, steer), a320, 1)
				worst = max(worst, CrossTrackNM(line, fix, s.Position))
			}
			t.Logf("%v kt at %v degrees: %.2f NM through", kts, angle, worst)
			assert.Less(t, worst, 0.3, "%v kt at %v degrees", kts, angle)
			assert.LessOrEqual(t, DistanceNM(s.Position, fix), 1.0)
		}
	}
}

// What an intercept leg does where there is nothing for its heading to meet.
func TestAnInterceptWithNothingToMeetEnds(t *testing.T) {
	fix := At(45, -75)
	at := func(brg, nm float64) State {
		return State{Position: Destination(fix, brg, nm), HeadingDeg: 90, GroundspeedKts: 250, AltitudeFt: 5000}
	}
	heading := Leg{Path: "VI", CourseDeg: 90}
	north := Leg{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 360}
	west := at(225, 15)
	for name, tc := range map[string]struct {
		next Leg
		s    State
		done bool
	}{
		"ahead":                    {north, west, false},
		"already across":           {north, at(135, 15), true},
		"the fix is behind":        {north, at(315, 15), true},
		"flown beside it":          {Leg{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 90}, west, true},
		"no course published":      {Leg{Path: "CF", Fix: fix, HasFix: true}, west, true},
		"no fix":                   {Leg{Path: "VA", CourseDeg: 360, AltitudeFt: 9000}, west, true},
		"an arc":                   {Leg{Path: "AF", Fix: fix, HasFix: true, CourseDeg: 360}, west, true},
		"a course from a fix":      {Leg{Path: "FA", Fix: fix, HasFix: true, CourseDeg: 360, AltitudeFt: 9000}, at(315, 15), false},
		"too far on from that fix": {Leg{Path: "FM", Fix: fix, HasFix: true, CourseDeg: 360}, at(350, 40), true},
	} {
		assert.Equal(t, tc.done, newIntercept(heading, []Leg{tc.next}).Steer(tc.s).Done, name)
	}
	turning := west
	turning.HeadingDeg = 200
	assert.False(t, newIntercept(heading, []Leg{{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 90}}).Steer(turning).Done, "not until it is on its heading")
	assert.True(t, newIntercept(Leg{Path: "VI"}, []Leg{north}).Steer(west).Done, "no heading published")
}

func TestAProcedureThatEndsOnAnInterceptGoesOnByItself(t *testing.T) {
	f := Airborne(State{Position: At(45, -75), AltitudeFt: 5000, HeadingDeg: 0, GroundspeedKts: 250}, a320)
	f.Toward(At(45, -70))
	f.Fly([]Leg{{Path: "CI", CourseDeg: 300}})
	advance(f, 120, nil)
	assert.InDelta(t, 90, f.State.HeadingDeg, 5)
}

// Algiers's MOGI1C: a heading to the track out of a fix, met past the fix.
func TestAnInterceptOfARouteJoinsItPastItsFirstFix(t *testing.T) {
	first, second := At(45, -75), At(46, -75)
	f := Airborne(State{Position: Destination(Destination(first, 0, 5), 270, 8), AltitudeFt: 5000, HeadingDeg: 60, GroundspeedKts: 250}, a320)
	f.Fly([]Leg{{Path: "VI", CourseDeg: 60}, {Path: "IF", Fix: first, HasFix: true}, {Path: "TF", Fix: second, HasFix: true}})
	advance(f, 1200, func(f *Flight) bool {
		require.Greater(t, f.State.Position.LatitudeDeg, 45.0, "never back to the first fix")
		return DistanceNM(f.State.Position, second) <= FixPassedNM
	})
	assert.LessOrEqual(t, DistanceNM(f.State.Position, second), FixPassedNM)
}
