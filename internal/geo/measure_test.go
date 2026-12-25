package geo_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// degreesMinutes is a coordinate as a book prints it.
func degreesMinutes(degrees, minutes float64) float64 { return degrees + minutes/60 }

// Los Angeles to Kennedy is the worked example of Ed Williams' Aviation
// Formulary: 2144 miles, setting out on 066, with a point 100 miles along at
// 34°37'N 116°33'W.
func TestLosAngelesToKennedyIsWhatTheFormularySays(t *testing.T) {
	losAngeles := geo.At(degreesMinutes(33, 57), -degreesMinutes(118, 24))
	kennedy := geo.At(degreesMinutes(40, 38), -degreesMinutes(73, 47))

	assert.InDelta(t, 2144, losAngeles.DistanceNM(kennedy), 2)
	assert.InDelta(t, 2144, kennedy.DistanceNM(losAngeles), 2, "as far back as out")
	assert.InDelta(t, 66, losAngeles.BearingTo(kennedy), 0.5)

	along := losAngeles.Destination(66, 100)
	assert.InDelta(t, degreesMinutes(34, 37), along.LatitudeDeg, 0.01)
	assert.InDelta(t, -degreesMinutes(116, 33), along.LongitudeDeg, 0.01)
}

// A degree of latitude is sixty miles, and so is one of longitude at the
// equator, whichever side of the date line its ends are.
func TestADegreeIsSixtyMiles(t *testing.T) {
	for name, test := range map[string]struct {
		from, to    geo.Point
		nm, bearing float64
	}{
		"north":                       {geo.At(45, -75), geo.At(46, -75), 60, 0},
		"south":                       {geo.At(45, -75), geo.At(44, -75), 60, 180},
		"east on the equator":         {geo.At(0, 10), geo.At(0, 11), 60, 90},
		"west on the equator":         {geo.At(0, 10), geo.At(0, 9), 60, 270},
		"east over the date line":     {geo.At(0, 179.5), geo.At(0, -179.5), 60, 90},
		"west over the date line":     {geo.At(0, -179.5), geo.At(0, 179.5), 60, 270},
		"equator to pole":             {geo.At(0, 30), geo.At(90, 30), 5400, 0},
		"half way round the equator":  {geo.At(0, 0), geo.At(0, 180), 10800, 90},
		"over the pole, 89 N to 89 N": {geo.At(89, 0), geo.At(89, 180), 120, 0},
	} {
		t.Run(name, func(t *testing.T) {
			assert.InEpsilon(t, test.nm, test.from.DistanceNM(test.to), 0.001)
			assert.InDelta(t, test.bearing, test.from.BearingTo(test.to), 1e-6)
		})
	}
}

// The World Geodetic System's own lengths of a degree: 111.1 km north at 45,
// and 78.8, 55.8 and 111.3 km east at 45, 60 and the equator.
func TestAnOffsetIsMetresEastAndNorth(t *testing.T) {
	for name, test := range map[string]struct {
		from, to    geo.Point
		east, north float64
	}{
		"north":                   {geo.At(44.95, -75), geo.At(45.05, -75), 0, 11_110},
		"south":                   {geo.At(45.05, -75), geo.At(44.95, -75), 0, -11_110},
		"east at 45":              {geo.At(45, -75), geo.At(45, -74.9), 7_885, 0},
		"west at 60 south":        {geo.At(-60, 20), geo.At(-60, 19.9), -5_580, 0},
		"east over the date line": {geo.At(0, 179.95), geo.At(0, -179.95), 11_132, 0},
		"west over the date line": {geo.At(0, -179.95), geo.At(0, 179.95), -11_132, 0},
	} {
		t.Run(name, func(t *testing.T) {
			east, north := test.from.OffsetMeters(test.to)
			assert.InDelta(t, test.east, east, 30)
			assert.InDelta(t, test.north, north, 30)
		})
	}
}

// A field's worth of ground, measured on the plane and on the sphere, is the
// same to a few parts in a thousand, in any direction.
func TestASurfaceDistanceAgreesWithTheGreatCircle(t *testing.T) {
	for name, to := range map[string]geo.Point{
		"along the runway": geo.At(45.3400, -75.6400),
		"across the field": geo.At(45.3000, -75.6500),
		"due west":         geo.At(45.3225, -75.7100),
	} {
		t.Run(name, func(t *testing.T) {
			ottawa := geo.At(45.3225, -75.6692)
			want := ottawa.DistanceNM(to) * geo.MetersPerNauticalMile
			assert.InEpsilon(t, want, ottawa.SurfaceMeters(to), 0.003)
		})
	}
}

// Sixty miles is a degree of latitude, and at 60 north two of longitude.
func TestAnAircraftIsAheadBySpeedAndTimeAlongItsTrack(t *testing.T) {
	for name, test := range map[string]struct {
		track, knots float64
		elapsed      time.Duration
		want         geo.Point
	}{
		"north":              {0, 120, 30 * time.Minute, geo.At(61, 20)},
		"east":               {90, 240, 15 * time.Minute, geo.At(60, 22)},
		"south":              {180, 60, time.Hour, geo.At(59, 20)},
		"west":               {270, 480, 450 * time.Second, geo.At(60, 18)},
		"a full turn past":   {450, 60, time.Hour, geo.At(60, 22)},
		"stopped":            {90, 0, time.Hour, geo.At(60, 20)},
		"no time at all":     {90, 450, 0, geo.At(60, 20)},
		"where it came from": {0, 60, -time.Hour, geo.At(59, 20)},
	} {
		t.Run(name, func(t *testing.T) {
			from := geo.At(60, 20)
			got := from.Ahead(test.track, test.knots, test.elapsed)
			assert.InDelta(t, test.want.LatitudeDeg, got.LatitudeDeg, 0.005)
			assert.InDelta(t, test.want.LongitudeDeg, got.LongitudeDeg, 0.005)
		})
	}
}

// Whether an aircraft is on a runway is how far it is from the pavement
// between the thresholds, so past the end it is the end that is measured from.
func TestDistanceFromASegmentIsFromItsNearestPoint(t *testing.T) {
	// 0.01 of a degree at the equator is 1113 metres.
	west, east := geo.At(0, 10), geo.At(0, 10.02)
	for name, test := range map[string]struct {
		at       geo.Point
		from, to geo.Point
		want     float64
	}{
		"on it":                     {geo.At(0, 10.01), west, east, 0},
		"beside its middle":         {geo.At(0.01, 10.01), west, east, 1113},
		"on the other side":         {geo.At(-0.01, 10.01), west, east, 1113},
		"beyond the far end":        {geo.At(0, 10.03), west, east, 1113},
		"short of the near end":     {geo.At(0, 9.99), west, east, 1113},
		"off a corner":              {geo.At(0.03, 10.06), west, east, 5566},
		"whichever way it is named": {geo.At(0.03, 10.06), east, west, 5566},
		"a segment with no length":  {geo.At(0.03, 10.04), west, west, 5566},
	} {
		t.Run(name, func(t *testing.T) {
			assert.InDelta(t, test.want, test.at.MetersFromSegment(test.from, test.to), 2)
		})
	}
}

// A position projected over the date line has its longitude wrapped to the
// other side.
func TestAnAircraftAheadOfTheDateLineIsOnItsOtherSide(t *testing.T) {
	for name, test := range map[string]struct{ from, track, want float64 }{
		"eastbound": {179.5, 90, -179.5},
		"westbound": {-179.5, 270, 179.5},
	} {
		t.Run(name, func(t *testing.T) {
			from := geo.At(60, test.from)
			got := from.Ahead(test.track, 60, 30*time.Minute)
			assert.True(t, got.Usable(), "%v", got)
			assert.InDelta(t, test.want, got.LongitudeDeg, 0.005)
		})
	}
}
