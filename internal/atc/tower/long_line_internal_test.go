package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The line for O'Hare's 22L on Victor, from a simulated flight: GJS4613 at the hold
// line, SKW5261 309 metres from the runway and ENY4131 362, nearer the end of
// 10L/28R. SKW5261 was lined up through GJS4613, and ENY4131 was told it was at 10L.
// Nobody left 22L again.
func TestALineLongerThanTheHoldLineIsStillALine(t *testing.T) {
	surface := contract.Surface{AirportID: "KORD", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "10L", LatitudeDeg: 41.9689863, LongitudeDeg: -87.9315632}, {Ident: "28R", LatitudeDeg: 41.9690623, LongitudeDeg: -87.8837878}}},
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "04R", LatitudeDeg: 41.9533624, LongitudeDeg: -87.8994235}, {Ident: "22L", LatitudeDeg: 41.9699153, LongitudeDeg: -87.8798039}}},
	}}
	line := []contract.Track{
		{ID: "1", Callsign: "GJS4613", LatitudeDeg: 41.971709, LongitudeDeg: -87.881877, OnGround: true, Motion: contract.MotionStopped},
		{ID: "2", Callsign: "SKW5261", LatitudeDeg: 41.971706, LongitudeDeg: -87.882669, OnGround: true, Motion: contract.MotionStopped},
		{ID: "3", Callsign: "ENY4131", LatitudeDeg: 41.971704, LongitudeDeg: -87.883463, OnGround: true, Motion: contract.MotionStopped},
	}
	on, found := runwayFor(surface, State{}, "22L", "")
	require.True(t, found)
	for i, track := range line {
		own := contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg, HeadingDeg: 89.8, OnGround: true}
		others := append(append([]contract.Track{}, line[:i]...), line[i+1:]...)
		_, queued := queuedBehind(on, contract.Input{World: contract.WorldView{Ownship: own, Tracks: others}})
		assert.Equal(t, i > 0, queued, "%s: only the first goes", track.Callsign)
		_, wrong := misplaced(surface, own, "22L")
		assert.False(t, wrong, "%s is in the line for 22L", track.Callsign)
	}
}
