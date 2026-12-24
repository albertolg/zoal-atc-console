package geo_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func TestAPointIsUsableWhenSomethingCouldBeThere(t *testing.T) {
	for name, test := range map[string]struct {
		point geo.Point
		want  bool
	}{
		"a field":                  {geo.At(45.32, -75.67), true},
		"on the equator":           {geo.At(0, 32.44), true},
		"on the prime meridian":    {geo.At(51.48, 0), true},
		"a pole":                   {geo.At(-90, 0), true},
		"the date line":            {geo.At(0, 180), true},
		"a metre from null island": {geo.At(0.00001, 0), true},
		"null island":              {geo.Point{}, false},
		"null island, with noise":  {geo.At(1e-7, -1e-9), false},
		"not a number":             {geo.At(math.NaN(), -75), false},
		"longitude not a number":   {geo.At(45, math.NaN()), false},
		"infinite":                 {geo.At(45, math.Inf(-1)), false},
		"off the top":              {geo.At(90.1, 0), false},
		"past the date line":       {geo.At(45, 180.1), false},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, test.want, test.point.Usable()) })
	}
}

func TestAClockPositionIsRelativeToTheHeading(t *testing.T) {
	for name, test := range map[string]struct {
		bearing, heading float64
		want             int
	}{
		"dead ahead":                     {bearing: 90, heading: 90, want: 12},
		"off the right wing":             {bearing: 180, heading: 90, want: 3},
		"behind":                         {bearing: 270, heading: 90, want: 6},
		"off the left wing":              {bearing: 0, heading: 90, want: 9},
		"across north":                   {bearing: 20, heading: 350, want: 1},
		"just short of twelve":           {bearing: 346, heading: 0, want: 12},
		"half way between rounds upward": {bearing: 45, heading: 0, want: 2},
		"a heading past a full turn":     {bearing: 30, heading: 720, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, geo.ClockPosition(test.bearing, test.heading))
		})
	}
}

func TestADestinationIsTheDistanceAndBearingItWasGiven(t *testing.T) {
	for name, test := range map[string]struct {
		from        geo.Point
		bearing, nm float64
	}{
		"across a terminal area": {geo.At(45.32, -75.67), 250, 12},
		"due north":              {geo.At(45, -75), 0, 60},
		"over the date line":     {geo.At(50, 179.5), 90, 200},
		"in the south":           {geo.At(-33.9, 151.2), 135, 500},
	} {
		t.Run(name, func(t *testing.T) {
			to := test.from.Destination(test.bearing, test.nm)
			assert.True(t, to.Usable())
			assert.InDelta(t, test.nm, test.from.DistanceNM(to), 1e-6)
			assert.InDelta(t, 0, math.Remainder(test.from.BearingTo(to)-test.bearing, 360), 1e-6)
		})
	}
}
