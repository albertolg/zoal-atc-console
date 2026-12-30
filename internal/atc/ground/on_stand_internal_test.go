package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An aircraft parked on a stand has its nose gear on the stand's point and reports itself
// behind it: a 777 by 28 metres, further than onStandMeters. It is on its stand all the
// same, and one of a type that parks nearer, standing as far back, has left it.
func TestALongAircraftParkedOnAStandIsOnIt(t *testing.T) {
	stand := geo.At(39.85, -104.67)
	field := newDiagram(contract.Surface{Nodes: []contract.SurfaceNode{
		{ID: "b32", Kind: contract.SurfaceParking, LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg},
	}})
	field.noseGearAhead = func(designator string) float64 {
		return map[string]float64{"B77W": 28.1, "C172": 1.5}[designator]
	}
	back := func(meters float64, designator string) contract.Track {
		at := stand.Destination(180, meters/1852)
		return contract.Track{AircraftType: designator, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			OnGround: true, Motion: contract.MotionStopped}
	}
	route := []string{"a", "b"}

	assert.True(t, onOtherStand(field, back(28, "B77W"), route), "its nose gear is on the point")
	assert.False(t, onOtherStand(field, back(28, "C172"), route), "a Cessna that far back has left the stand")
	assert.True(t, onOtherStand(field, back(10, "C172"), route))
	assert.False(t, onOtherStand(field, back(28, "ZZZZ"), route), "a type with nothing published is measured as before")
	assert.False(t, onOtherStand(field, back(28, "B77W"), []string{"b32"}), "the stand the route leads to is not another")

	field.noseGearAhead = nil
	assert.False(t, onOtherStand(field, back(28, "B77W"), route), "with no sizes published, as before")
	assert.True(t, onOtherStand(field, back(10, "B77W"), route))
}
