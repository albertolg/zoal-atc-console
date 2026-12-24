package geo_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A path of a degree north and then two degrees east at the equator's scale:
// sixty miles, then a hundred and twenty.
func TestAPlaceAlongAPathIsMeasuredThroughItsTurns(t *testing.T) {
	start, turn, end := geo.At(-1, 10), geo.At(0, 10), geo.At(0, 12)
	path := []geo.Point{start, turn, end}
	for name, test := range map[string]struct {
		path []geo.Point
		nm   float64
		want geo.Point
	}{
		"on the first leg":             {path, 30, geo.At(-0.5, 10)},
		"on the second":                {path, 120, geo.At(0, 11)},
		"at its start":                 {path, 0, start},
		"behind its start":             {path, -10, start},
		"past its end":                 {path, 500, end},
		"through a point named twice":  {[]geo.Point{start, start, turn, turn, end}, 120, geo.At(0, 11)},
		"a path of one point":          {[]geo.Point{turn}, 40, turn},
		"a path that goes nowhere":     {[]geo.Point{turn, turn}, 40, turn},
		"no path, which is no place":   {nil, 40, geo.Point{}},
		"no path and nothing to cover": {nil, 0, geo.Point{}},
	} {
		t.Run(name, func(t *testing.T) {
			got := geo.PointAlong(test.path, test.nm)
			assert.InDelta(t, test.want.LatitudeDeg, got.LatitudeDeg, 0.002)
			assert.InDelta(t, test.want.LongitudeDeg, got.LongitudeDeg, 0.002)
		})
	}
}

// A Pacific route crosses the date line in the middle of the ocean, not by way
// of Greenwich.
func TestAPathAcrossTheDateLineGoesTheShortWay(t *testing.T) {
	for name, path := range map[string][]geo.Point{
		"eastbound": {geo.At(50, 179), geo.At(50, -179)},
		"westbound": {geo.At(50, -179), geo.At(50, 179)},
	} {
		t.Run(name, func(t *testing.T) {
			whole := path[0].DistanceNM(path[1])
			for _, part := range []float64{0.25, 0.5, 0.75} {
				at := geo.PointAlong(path, whole*part)
				assert.True(t, at.Usable(), "%v", at)
				assert.InDelta(t, whole*part, path[0].DistanceNM(at), 0.1)
				assert.InDelta(t, whole*(1-part), path[1].DistanceNM(at), 0.1)
			}
		})
	}
}
