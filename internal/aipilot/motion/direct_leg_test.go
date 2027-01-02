package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Three arrivals at a simulated Los Angeles (klax/10, 1 January 2027) were sent to
// HLYWD from beside it and flew round it for 40 minutes, 65 minutes and until the end.
func TestAFixInsideTheTurnIsFlownOver(t *testing.T) {
	for name, s := range map[string]State{
		"SKW3502, abeam it":   {Position: At(34.0068, -116.3327), HeadingDeg: 275, GroundspeedKts: 420},
		"EJA507, ahead of it": {Position: At(33.9977, -116.2188), HeadingDeg: 275.1, GroundspeedKts: 420},
		"SWA2521, abeam it":   {Position: At(34.0071, -116.3380), HeadingDeg: 275, GroundspeedKts: 450},
		"on the left":         {Position: Destination(hlywd, 30, 4), HeadingDeg: 300, GroundspeedKts: 420},
		"close, slower":       {Position: Destination(hlywd, 180, 2), HeadingDeg: 270, GroundspeedKts: 250},
		"in the turn already": {Position: Destination(hlywd, 180, 5), HeadingDeg: 275, GroundspeedKts: 420, TurnRateDegPerSec: 1.2},
	} {
		t.Run(name, func(t *testing.T) {
			s.AltitudeFt = 30000
			leg := NewLeg(Leg{Path: "IF", Fix: hlywd, HasFix: true}, s.Position)
			turned, seconds := 0.0, 0.0
			for ; seconds < 1200; seconds += 0.5 {
				steer := leg.Steer(s)
				if steer.Done {
					break
				}
				before := s.HeadingDeg
				s = Step(s, Steering(Targets{}, steer), a320, 0.5)
				turned += math.Abs(AngleDiff(before, s.HeadingDeg))
			}
			require.LessOrEqual(t, DistanceNM(s.Position, hlywd), FixPassedNM, "it is flown over, not left out")
			assert.Less(t, seconds, 480.0)
			assert.Less(t, turned, 400.0, "once round at most")
		})
	}
}

// A fix there is room to turn to is turned to at once.
func TestAFixOutsideTheTurnIsTurnedToAtOnce(t *testing.T) {
	s := State{Position: At(34, -116), HeadingDeg: 270, GroundspeedKts: 420, AltitudeFt: 30000}
	for _, bearing := range []float64{0, 90, 180, 271} {
		fix := Destination(s.Position, bearing, 15)
		steer := NewLeg(Leg{Path: "DF", Fix: fix, HasFix: true}, s.Position).Steer(s)
		assert.InDelta(t, 0, AngleDiff(BearingDeg(s.Position, fix), steer.TrackDeg), 0.01, "bearing %.0f", bearing)
	}
}
