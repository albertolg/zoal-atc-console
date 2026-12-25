package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// O'Hare's 27L at Papa Papa, from a simulated flight: UAL1643 at the hold line and
// UAL2333 19 metres from it, round the corner and 15 farther from the runway. That was
// the least that counted, so UAL2333 was in the line at one report and not at the next.
// It was cleared for takeoff through UAL1643, and nobody left 27L again.
func TestTheOneRoundTheCornerFromTheHoldLineIsSecond(t *testing.T) {
	surface := contract.Surface{AirportID: "KORD", Runways: []contract.Runway{{WidthFt: 150, Ends: []contract.RunwayEnd{
		{Ident: "09R", LatitudeDeg: 41.9838890, LongitudeDeg: -87.9315728}, {Ident: "27L", LatitudeDeg: 41.9838935, LongitudeDeg: -87.8902081}}}}}
	on, found := runwayFor(surface, State{}, "27L", "")
	require.True(t, found)
	first := contract.AircraftState{LatitudeDeg: 41.982934, LongitudeDeg: -87.890357, HeadingDeg: 358.2, OnGround: true}
	second := contract.AircraftState{LatitudeDeg: 41.982796, LongitudeDeg: -87.890485, HeadingDeg: 65.9, OnGround: true}
	behind := func(own, other contract.AircraftState) bool {
		_, queued := queuedBehind(on, contract.Input{World: contract.WorldView{Ownship: own, Tracks: []contract.Track{{
			ID: "other", LatitudeDeg: other.LatitudeDeg, LongitudeDeg: other.LongitudeDeg, GroundTrackDeg: other.HeadingDeg,
			OnGround: true, Motion: contract.MotionStopped}}}})
		return queued
	}
	assert.True(t, behind(second, first), "UAL2333 waits for UAL1643")
	nearer := second
	nearer.LatitudeDeg += 0.00004
	assert.True(t, behind(nearer, first), "and four metres closer to the runway too")
	assert.False(t, behind(first, second), "and UAL1643 for nobody")
}
