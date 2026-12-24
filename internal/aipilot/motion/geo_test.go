package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrackGeometry(t *testing.T) {
	a, b := At(45, -75), At(46, -75) // due north
	assert.InDelta(t, 60.04, DistanceNM(a, b), 0.05)
	assert.InDelta(t, 0, BearingDeg(a, b), 0.01)
	east := Destination(At(45.5, -75), 90, 2)
	assert.InDelta(t, 2, CrossTrackNM(a, b, east), 0.01, "right of a northbound course is east")
	assert.InDelta(t, -2, CrossTrackNM(a, b, Destination(At(45.5, -75), 270, 2)), 0.01)
	assert.InDelta(t, 30, AlongTrackNM(a, b, east), 0.1)
	assert.InDelta(t, -10, AlongTrackNM(a, b, At(45-10.0/60, -75)), 0.1, "behind the start")
	assert.InDelta(t, 90, AngleDiff(0, 90), 1e-9)
	assert.InDelta(t, -20, AngleDiff(10, 350), 1e-9)
}
