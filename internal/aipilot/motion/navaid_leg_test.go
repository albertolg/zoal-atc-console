package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Los Angeles off 24R on GMN7: 251 magnetic to the 154 radial of Santa Monica,
// whose variation is 15 degrees east.
func TestADepartureEndsItsHeadingOnTheRadial(t *testing.T) {
	smo := At(34.010244444, -118.456716667)
	s := State{Position: At(33.9515, -118.4240), AltitudeFt: 520, HeadingDeg: 262.3, GroundspeedKts: 170}
	leg := Leg{Path: "VR", CourseDeg: 262.3, Navaid: smo, RadialDeg: 169}
	end, done := fly(t, NewLeg(leg, s.Position), s, 600)
	require.True(t, done)
	assert.InDelta(t, 169, BearingDeg(smo, end.Position), 1.5)

	f := Airborne(s, a320)
	f.Toward(At(35, -118.4))
	f.Fly([]Leg{leg, {Path: "DF", Fix: At(34.5, -118.5), HasFix: true}})
	advance(f, 1200, func(f *Flight) bool { return DistanceNM(f.State.Position, At(34.5, -118.5)) <= FixPassedNM })
	assert.LessOrEqual(t, DistanceNM(f.State.Position, At(34.5, -118.5)), FixPassedNM, "and on along the SID")
}

func TestALegEndsAtItsDistance(t *testing.T) {
	navaid := At(45, -75)
	for name, tc := range map[string]struct {
		bearing, away, distance, ends float64
	}{
		"outbound":            {270, 1, 5, 5},
		"inbound":             {270, 20, 5, 5},
		"over it and out":     {270, 2, 6, 6},
		"past it already":     {90, 7, 5, 7},
		"never as near as it": {330, 20, 5, 20},
	} {
		s := State{Position: Destination(navaid, tc.bearing, tc.away), AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}
		end, done := fly(t, NewLeg(Leg{Path: "CD", CourseDeg: 90, Navaid: navaid, DistanceNM: tc.distance}, s.Position), s, 900)
		require.True(t, done, name)
		assert.InDelta(t, tc.ends, DistanceNM(navaid, end.Position), 0.1, name)
	}
}

func TestALegEndsOnItsRadial(t *testing.T) {
	navaid := At(45, -75)
	for name, tc := range map[string]struct {
		radial float64
		ends   bool
	}{
		"crossed ahead":          {180, true},
		"crossed further ahead":  {120, true},
		"behind the navaid":      {360, false},
		"already crossed":        {260, false},
		"never, flown beside it": {90, false},
	} {
		// Eastbound, 5 NM south of the navaid and 10 west.
		s := State{Position: Destination(Destination(navaid, 180, 5), 270, 10), AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}
		g := NewLeg(Leg{Path: "VR", CourseDeg: 90, Navaid: navaid, RadialDeg: tc.radial}, s.Position)
		if !tc.ends {
			assert.True(t, g.Steer(s).Done, name)
			continue
		}
		end, done := fly(t, g, s, 1200)
		require.True(t, done, name)
		assert.InDelta(t, tc.radial, BearingDeg(navaid, end.Position), 1.5, name)
	}
	turning := State{Position: Destination(navaid, 180, 5), AltitudeFt: 5000, HeadingDeg: 270, GroundspeedKts: 250}
	assert.False(t, NewLeg(Leg{Path: "VR", CourseDeg: 90, Navaid: navaid, RadialDeg: 200}, turning.Position).Steer(turning).Done, "not until it is on its heading")
}

func TestALegWithNoPublishedEndEndsAtOnce(t *testing.T) {
	s := State{Position: At(45, -75), AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}
	for _, leg := range []Leg{
		{Path: "VD", CourseDeg: 90}, {Path: "CD", CourseDeg: 90}, {Path: "VR", CourseDeg: 90}, {Path: "CR", CourseDeg: 90},
		{Path: "CD", Navaid: At(45, -75), DistanceNM: 5}, {Path: "CR", Navaid: At(45, -75), RadialDeg: 20},
	} {
		assert.True(t, NewLeg(leg, s.Position).Steer(s).Done, leg.Path)
	}
}

func TestLegsToANavaidFlyOnTheSame(t *testing.T) {
	navaid := At(45, -75)
	f := Airborne(State{Position: Destination(navaid, 270, 10), AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}, a320)
	f.Fly([]Leg{
		{Path: "CD", CourseDeg: 90, Navaid: navaid, DistanceNM: 4},
		{Path: "CR", CourseDeg: 45, Navaid: navaid, RadialDeg: 350},
		{Path: "DF", Fix: At(46, -75), HasFix: true},
	})
	advance(f, 10, nil)
	require.Equal(t, SteererDistance, f.Snapshot().Steerer.Kind)
	fliesOnTheSame(t, f, 900, nil)
}
