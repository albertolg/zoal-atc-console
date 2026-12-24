package navdata

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func ring(points ...[2]float32) []byte {
	blob := binary.BigEndian.AppendUint32(nil, uint32(len(points)))
	for _, point := range points {
		blob = binary.BigEndian.AppendUint32(blob, math.Float32bits(point[0]))
		blob = binary.BigEndian.AppendUint32(blob, math.Float32bits(point[1]))
	}
	return blob
}

func square(south, west, north, east float64) []Point {
	return []Point{
		{LatitudeDeg: south, LongitudeDeg: west}, {LatitudeDeg: north, LongitudeDeg: west},
		{LatitudeDeg: north, LongitudeDeg: east}, {LatitudeDeg: south, LongitudeDeg: east},
	}
}

func TestARingIsLongitudeThenLatitude(t *testing.T) {
	points := decodeRing(ring([2]float32{-75.7, 45.4}, [2]float32{-75.6, 45.5}, [2]float32{-75.5, 45.4}))
	require.Len(t, points, 3)
	assert.InDelta(t, 45.4, points[0].LatitudeDeg, 0.001)
	assert.InDelta(t, -75.7, points[0].LongitudeDeg, 0.001)
	assert.Nil(t, decodeRing(ring([2]float32{0, 95})), "a latitude past the pole is not a point")
}

// The oceanic table's rectangles take the published outline, and keep their
// own HF channels.
func TestAnOceanicAreaIsDrawnOnItsPublishedOutline(t *testing.T) {
	facilities := oceanicFacilities()
	published := navigraphBoundary{Type: "FIR", Name: "GANDER OCEANIC", CeilingFt: 60000, Points: square(45, -63, 65, -30)}
	out, outlined, _ := applyRegions(facilities, []navigraphBoundary{published})
	assert.Equal(t, 1, outlined)
	assert.Equal(t, published.Points, out[0].Airspace[0].Points)
	assert.Equal(t, facilities[0].Frequencies, out[0].Frequencies)
}

func TestARegionNobodyWorksGetsACentre(t *testing.T) {
	fir := navigraphBoundary{Type: "FIR", Name: "GANDER DOMESTIC", CeilingFt: 24000, Hz: 119_700_000, Points: square(44, -65, 58, -51)}
	uir := fir
	uir.Type, uir.FloorFt, uir.CeilingFt = "UIR", 24000, 60000
	out, _, added := applyRegions(nil, []navigraphBoundary{fir, uir})
	require.Equal(t, 1, added)
	assert.Equal(t, "Gander", out[0].Name)
	assert.Equal(t, contract.RoleCenter, out[0].Role)
	assert.Equal(t, []contract.FrequencyHz{119_700_000}, out[0].Frequencies)
	assert.Len(t, out[0].Airspace, 2, "the UIR over it is the same centre higher up")
}

// atc.dat files Gander Centre as GANDER OCEANIC; a centre already working the
// middle of a region is that region's, whatever it is called.
func TestARegionACentreAlreadyWorksIsLeftToIt(t *testing.T) {
	existing := []Facility{{Name: "GANDER OCEANIC", Role: contract.RoleCenter,
		Airspace: []Volume{{FloorFt: 0, CeilingFt: 60000, Points: square(40, -70, 66, -30)}}}}
	fir := navigraphBoundary{Type: "FIR", Name: "GANDER DOMESTIC", CeilingFt: 60000, Hz: 119_700_000, Points: square(44, -65, 58, -51)}
	_, _, added := applyRegions(existing, []navigraphBoundary{fir})
	assert.Zero(t, added)
}
