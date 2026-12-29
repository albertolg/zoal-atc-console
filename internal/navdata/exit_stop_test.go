package navdata

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func surfaceOf(t *testing.T, field string) contract.Surface {
	t.Helper()
	body, err := os.ReadFile("../atc/ground/testdata/" + field + "_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return surface
}

// toOther is how far a point is from the nearest taxiway that is not the exit's own.
func toOther(at motion.Point, others [][2]motion.Point) float64 {
	nearest := math.Inf(1)
	for _, segment := range others {
		nearest = min(nearest, at.MetersFromSegment(segment[0], segment[1]))
	}
	return nearest
}

// waysOff is what every exit of a field gives: its hold line, and the way on from there as
// it is drawn and as an aircraft of this size drives it.
func waysOff(surface contract.Surface, size motion.Size, each func(hold contract.SurfaceNode, drawn, driven []motion.Point)) {
	for _, hold := range surface.Nodes {
		runway, found := surface.FindRunway(hold.Runway)
		if hold.Kind != contract.SurfaceRunwayHold || !found || len(runway.Ends) != 2 {
			continue
		}
		endA := motion.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
		endB := motion.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg)
		drawn, short := exitAlong(surface, hold, endA, endB)
		if len(drawn) == 0 || short {
			continue
		}
		each(hold, drawn, stopsClear(surface, hold, drawn, size))
	}
}

func metersPast(hold contract.SurfaceNode, way []motion.Point) float64 {
	total, at := 0.0, motion.At(hold.LatitudeDeg, hold.LongitudeDeg)
	for _, point := range way {
		total += motion.DistanceNM(at, point) * motion.MetresPerNM
		at = point
	}
	return total
}

// UAL318, a B739, left 35L at Denver by M6 and stopped on Mike, where one aircraft after
// another taxied through it (28 Dec).
func TestAnExitEndsShortOfTheParallelTaxiway(t *testing.T) {
	surface, size := surfaceOf(t, "kden"), motion.PerformanceOf("B739").Size
	require.InDelta(t, 42.1, size.LengthM, 0.1)
	found := false
	waysOff(surface, size, func(hold contract.SurfaceNode, drawn, driven []motion.Point) {
		if hold.ID != "n196" {
			return
		}
		found = true
		others := otherTaxiways(surface, hold, drawn[0])
		assert.Less(t, toOther(drawn[len(drawn)-1], others), 5.0, "it ended on Mike")
		assert.Greater(t, toOther(driven[len(driven)-1], others), 47.0)
		assert.InDelta(t, size.LengthM/2+tailPastHoldM, metersPast(hold, driven), 0.5)
	})
	require.True(t, found)
}

// Whatever the field and the aircraft, the tail is past the hold line, and an exit without
// the room for that ends where it did.
func TestAShorterExitKeepsTheTailPastTheHoldLine(t *testing.T) {
	for _, field := range []string{"kden", "kord", "klax", "kmia"} {
		surface := surfaceOf(t, field)
		for _, designator := range []string{"E75L", "B738", "B739", "B752", "B77W", ""} {
			size := motion.PerformanceOf(designator).Size
			exits, before, after := 0, 0, 0
			waysOff(surface, size, func(hold contract.SurfaceNode, drawn, driven []motion.Point) {
				exits++
				others := otherTaxiways(surface, hold, drawn[0])
				if toOther(drawn[len(drawn)-1], others) < taxiwayClearM {
					before++
				}
				if toOther(driven[len(driven)-1], others) < taxiwayClearM {
					after++
				}
				if length := metersPast(hold, driven); length < metersPast(hold, drawn)-0.5 {
					assert.GreaterOrEqual(t, length, size.LengthM/2+tailPastHoldM-0.5, "%s %s", field, hold.ID)
				} else {
					assert.Equal(t, drawn, driven)
				}
			})
			assert.LessOrEqual(t, after, before)
			if designator == "" {
				assert.Equal(t, before, after, "without a published size nothing changes")
			}
			t.Logf("%s %4s: %d exits, on another taxiway %d before, %d after", field, designator, exits, before, after)
		}
	}
}
