package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func grid(value func(east, north int) float32) []float32 {
	values := make([]float32, declinationColumns*declinationRows)
	for x := range declinationColumns {
		for y := range declinationRows {
			values[x*declinationRows+y] = value(x, y)
		}
	}
	return values
}

// The grid is longitude-major from 0°E and latitude from 90°S, which is how the
// export lays it out: Ottawa at 45.3N 75.7W is column 284, row 135.
func TestDeclinationIsReadAtTheCellTheExportFilesItUnder(t *testing.T) {
	values := grid(func(east, north int) float32 {
		if east == 284 && north == 135 {
			return -12.66
		}
		return 0
	})
	value, found := declinationAt(values, 45, -76)
	require.True(t, found)
	assert.InDelta(t, -12.66, value, 0.001)
}

func TestDeclinationIsInterpolatedBetweenWholeDegrees(t *testing.T) {
	values := grid(func(east, north int) float32 { return float32(east) / 10 })
	value, found := declinationAt(values, 10, 10.5)
	require.True(t, found)
	assert.InDelta(t, 1.05, value, 0.001)
}

// Near a magnetic pole neighbouring cells can read 179 and -179; the average of
// those is about 180, not 0.
func TestDeclinationIsInterpolatedAsAnAngle(t *testing.T) {
	values := grid(func(east, north int) float32 {
		if east%2 == 0 {
			return 179
		}
		return -179
	})
	value, found := declinationAt(values, 80, 0.5)
	require.True(t, found)
	assert.InDelta(t, 180, abs(value), 0.001)
}

func TestNoGridIsNoAnswer(t *testing.T) {
	_, found := declinationAt(nil, 45, -75)
	assert.False(t, found)
}

func abs(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}
