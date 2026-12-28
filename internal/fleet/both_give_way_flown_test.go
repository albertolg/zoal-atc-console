package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// AAL2419 and AAL947 where they stood at O'Hare for 88 minutes, each giving way
// to the other. Every sky sends the same one first, and the other after it.
func TestTheSkySendsOneOfTwoGivingWayToEachOther(t *testing.T) {
	join, end := motion.At(41.977635, -87.895234), motion.At(41.97861, -87.894329)
	corner := motion.At(41.977639, -87.894332)
	taxiing := func(at motion.Point, heading float64, route ...motion.Point) *motion.Flight {
		f := motion.Parked(at, heading, 650, motion.PerformanceOf("B738"))
		f.Taxi(append(route, join, corner, end, motion.At(41.980242, -87.892308)), nil)
		f.GiveWay(join)
		return f
	}
	for range 5 {
		f := newSky(&nowhere{}, nil)
		f.add("ai:tt:388505", taxiing(motion.At(41.977143, -87.895238), 0.3, motion.At(41.976754, -87.895241)),
			"KORD", "KCLT", nil, wire.TelemetrySnapshot{})
		f.add("ai:tt:374665", taxiing(motion.At(41.977826, -87.895831), 90.5, motion.At(41.977826, -87.895902),
			motion.At(41.977822, -87.895238)), "KORD", "KDCA", nil, wire.TelemetrySnapshot{})
		aal947, aal2419 := f.flights["ai:tt:388505"], f.flights["ai:tt:374665"]
		stood, start := aal947.flight.State.Position, aal947.simulated
		if aal2419.simulated.After(start) {
			start = aal2419.simulated
		}
		f.flyTo(start.Add(8 * time.Second))
		require.Positive(t, aal2419.flight.State.GroundspeedKts)
		require.Equal(t, stood, aal947.flight.State.Position)
		f.flyTo(start.Add(3 * time.Minute))
		for _, flown := range []*flown{aal2419, aal947} {
			assert.Greater(t, motion.DistanceNM(flown.flight.State.Position, join)*motion.MetresPerNM, 100.0)
		}
	}
}
