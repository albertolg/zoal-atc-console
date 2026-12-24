package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// oaklandLike is a boundary drawn across the 180th meridian the way atc.dat
// draws Oakland Oceanic: from just east of the date line to just west of it.
func oaklandLike() Volume {
	return Volume{FloorFt: 0, CeilingFt: 60000, Points: []Point{
		{LatitudeDeg: 30, LongitudeDeg: 170},
		{LatitudeDeg: 30, LongitudeDeg: 179.999983},
		{LatitudeDeg: 30, LongitudeDeg: -179.999983},
		{LatitudeDeg: 30, LongitudeDeg: -140},
		{LatitudeDeg: 10, LongitudeDeg: -140},
		{LatitudeDeg: 10, LongitudeDeg: -179.999983},
		{LatitudeDeg: 10, LongitudeDeg: 179.999983},
		{LatitudeDeg: 10, LongitudeDeg: 170},
	}}
}

// Read as plain longitudes, the edge back across the date line spans the
// planet the other way, and Ottawa was inside Oakland Oceanic.
func TestABoundaryAcrossTheDateLineDoesNotContainTheOtherSideOfThePlanet(t *testing.T) {
	ocean := oaklandLike()

	assert.False(t, ocean.Contains(45.46, -76.05, 11000), "Ottawa")
	assert.False(t, ocean.Contains(20, 0, 30000), "the prime meridian")
	assert.False(t, ocean.Contains(20, 160, 30000), "west of its western edge")
	assert.False(t, ocean.Contains(20, -130, 30000), "east of its eastern edge")
}

func TestABoundaryAcrossTheDateLineContainsBothSidesOfIt(t *testing.T) {
	ocean := oaklandLike()

	assert.True(t, ocean.Contains(20, 175, 30000), "east longitude, west of the line")
	assert.True(t, ocean.Contains(20, 180, 30000), "on it")
	assert.True(t, ocean.Contains(20, -175, 30000), "west longitude, east of the line")
	assert.True(t, ocean.Contains(20, -150, 30000))
}

// The smallest-volume rule compares footprints, and a box spanning every
// longitude made the ocean look 340 degrees wide instead of 50.
func TestABoundaryAcrossTheDateLineIsMeasuredTheShortWayRound(t *testing.T) {
	ocean := Facility{Airspace: []Volume{oaklandLike()}}

	assert.InDelta(t, 20*50, ocean.footprint(), 0.01)
}

// Every boundary that does not cross the line is tested exactly as before.
func TestABoundaryClearOfTheDateLineIsUnchanged(t *testing.T) {
	ottawa := Volume{FloorFt: 5000, CeilingFt: 12500, Points: []Point{
		{LatitudeDeg: 45.0, LongitudeDeg: -76.3},
		{LatitudeDeg: 45.0, LongitudeDeg: -75.2},
		{LatitudeDeg: 45.7, LongitudeDeg: -75.2},
		{LatitudeDeg: 45.7, LongitudeDeg: -76.3},
	}}

	assert.True(t, ottawa.Contains(45.46, -76.05, 11000))
	assert.False(t, ottawa.Contains(45.46, -76.35, 11000))
	assert.False(t, ottawa.Contains(45.46, -76.05, 13000))
	assert.InDelta(t, 0.7*1.1, (&Facility{Airspace: []Volume{ottawa}}).footprint(), 0.0001)
}
