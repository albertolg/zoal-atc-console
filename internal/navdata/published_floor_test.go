package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Vancouver's terminal shelves are published from 2,501 feet, over a tower's
// zone that ends at 2,500. An altitude between the two is the shelf's.
func TestAPublishedFloorMeetsTheLimitBelowIt(t *testing.T) {
	square := []navdata.Point{
		{LatitudeDeg: 49, LongitudeDeg: -124}, {LatitudeDeg: 49, LongitudeDeg: -123},
		{LatitudeDeg: 50, LongitudeDeg: -123}, {LatitudeDeg: 50, LongitudeDeg: -124},
	}
	zone := navdata.Volume{FloorFt: 0, CeilingFt: 2500, Points: square}
	shelf := navdata.Volume{FloorFt: 2501, CeilingFt: 4500, Points: square}

	for _, altitude := range []float64{2500, 2500.25, 2500.9, 2501} {
		assert.True(t, zone.Contains(49.5, -123.5, altitude) || shelf.Contains(49.5, -123.5, altitude),
			"%v feet is in the zone or the shelf over it", altitude)
	}
	assert.True(t, shelf.Contains(49.5, -123.5, 2500.25))
	assert.False(t, shelf.Contains(49.5, -123.5, 2400), "a floor is still a floor")
	assert.False(t, zone.Contains(49.5, -123.5, 2500.25), "a ceiling is still a ceiling")
}
