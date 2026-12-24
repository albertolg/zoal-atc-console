// Package geo is a place on the earth and the measurements between places.
//
// It is the one place this console measures from. A distance used to be worked
// out a dozen ways: on a sphere by surveillance, routing, the dataset and the
// dashboard, on a plane at sixty miles to the degree by a centre, and on a
// plane at 111,320 metres to the degree by a terminal controller. They agreed
// to a tenth of a percent, which is to say they did not agree, and two
// positions could measure one pair of aircraft and disagree about whether they
// were three miles apart.
package geo

import (
	"math"
	"time"
)

// Point is a place on the earth, in degrees.
//
// A latitude and a longitude are one fact, and passing them as two floats made
// every distance a call with four of them in an order nothing checks. The
// facts a controller measures between — an aircraft, a target, an airport, a
// fix, a runway end, a node on the diagram — each say where they are with
// Position, which answers a Point.
type Point struct {
	LatitudeDeg  float64
	LongitudeDeg float64
}

// At is the point at a latitude and longitude.
func At(latitudeDeg, longitudeDeg float64) Point {
	return Point{LatitudeDeg: latitudeDeg, LongitudeDeg: longitudeDeg}
}

// Usable reports whether this is a place an aircraft or a fix could be:
// finite, on the earth, and not null island.
//
// Null island is every broken feed's answer and every unset value's, so a
// point within a millionth of a degree of it, a tenth of a metre, is no
// position. Nothing this console works is there.
func (p *Point) Usable() bool {
	lat, lon := math.Abs(p.LatitudeDeg), math.Abs(p.LongitudeDeg)
	if math.IsNaN(lat) || math.IsNaN(lon) || lat > 90 || lon > 180 {
		return false
	}
	return lat > 1e-6 || lon > 1e-6
}

const (
	// earthRadiusNM is the mean radius of the earth, which makes a minute of
	// arc on a great circle a nautical mile to four figures.
	earthRadiusNM = 3440.065

	// MetersPerNauticalMile is the metre the nautical mile is made of, for
	// the code that measures in metres rather than in the miles a controller
	// is given.
	MetersPerNauticalMile = 1852.0

	metersPerDegreeLatitude = 111_320.0
)

// DistanceNM is how far away another point is along the great circle between
// them, in nautical miles. It is right at any range and across the date line,
// which a centre and an oceanic position both work.
func (p *Point) DistanceNM(to Point) float64 {
	phi1, phi2 := radians(p.LatitudeDeg), radians(to.LatitudeDeg)
	dphi, dlon := phi2-phi1, radians(to.LongitudeDeg-p.LongitudeDeg)
	a := math.Sin(dphi/2)*math.Sin(dphi/2) +
		math.Cos(phi1)*math.Cos(phi2)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * earthRadiusNM * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// BearingTo is the true course to set out on for another point: the initial
// bearing of the great circle, in degrees from north through east.
func (p *Point) BearingTo(to Point) float64 {
	phi1, phi2 := radians(p.LatitudeDeg), radians(to.LatitudeDeg)
	dlon := radians(to.LongitudeDeg - p.LongitudeDeg)
	y := math.Sin(dlon) * math.Cos(phi2)
	x := math.Cos(phi1)*math.Sin(phi2) - math.Sin(phi1)*math.Cos(phi2)*math.Cos(dlon)
	return math.Mod(degrees(math.Atan2(y, x))+360, 360)
}

// Destination is the point a distance away along the great circle that sets out
// on a true bearing: the inverse of DistanceNM and BearingTo.
func (p *Point) Destination(bearingDeg, distanceNM float64) Point {
	arc, theta := distanceNM/earthRadiusNM, radians(bearingDeg)
	phi1, lon1 := radians(p.LatitudeDeg), radians(p.LongitudeDeg)
	phi2 := math.Asin(math.Sin(phi1)*math.Cos(arc) + math.Cos(phi1)*math.Sin(arc)*math.Cos(theta))
	lon2 := lon1 + math.Atan2(math.Sin(theta)*math.Sin(arc)*math.Cos(phi1), math.Cos(arc)-math.Sin(phi1)*math.Sin(phi2))
	return At(degrees(phi2), math.Mod(degrees(lon2)+540, 360)-180)
}

// OffsetMeters is how far east and north of this point another is, on a plane
// through the pair.
//
// This is the one measurement that is deliberately not on the sphere. Geometry
// along a runway, a final or a taxiway needs an east and a north to project
// onto, and across an airport or a terminal area a plane is exact to
// centimetres. It is not a distance between two aircraft: that is DistanceNM.
func (p *Point) OffsetMeters(to Point) (east, north float64) {
	meanLatitude := (p.LatitudeDeg + to.LatitudeDeg) / 2 * math.Pi / 180
	return eastwardDegrees(p.LongitudeDeg, to.LongitudeDeg) * metersPerDegreeLatitude * math.Cos(meanLatitude),
		(to.LatitudeDeg - p.LatitudeDeg) * metersPerDegreeLatitude
}

// SurfaceMeters is how far apart two places on one airport are, in metres,
// measured on that plane.
func (p *Point) SurfaceMeters(to Point) float64 {
	east, north := p.OffsetMeters(to)
	return math.Hypot(east, north)
}

// Ahead is where an aircraft at this point will be after flying for a while at
// a speed and on a track, on the plane a scope draws.
func (p *Point) Ahead(trackDeg, groundspeedKts float64, elapsed time.Duration) Point {
	meters := groundspeedKts * elapsed.Hours() * MetersPerNauticalMile
	heading := trackDeg * math.Pi / 180
	return At(
		p.LatitudeDeg+meters*math.Cos(heading)/metersPerDegreeLatitude,
		wrapped(p.LongitudeDeg+meters*math.Sin(heading)/(metersPerDegreeLatitude*math.Cos(p.LatitudeDeg*math.Pi/180))),
	)
}

// ClockPosition is where a true bearing falls on the clock face of an aircraft
// pointing along a true heading, 1 to 12: dead ahead is twelve o'clock, off
// the right wing three. "Two o'clock" means nothing without the heading, which
// is why it is an argument.
func ClockPosition(bearingDeg, headingDeg float64) int {
	off := math.Mod(math.Mod(bearingDeg-headingDeg, 360)+360, 360)
	clock := int(math.Round(off/30)) % 12
	if clock == 0 {
		return 12
	}
	return clock
}

// eastwardDegrees is the longitude difference the short way round, so two
// places either side of the date line are two degrees apart and not 358.
func eastwardDegrees(from, to float64) float64 {
	difference := to - from
	switch {
	case difference > 180:
		return difference - 360
	case difference < -180:
		return difference + 360
	}
	return difference
}

// wrapped is a longitude carried past the date line, as the one it is on the
// other side. One already in range is returned exactly as it was.
func wrapped(longitudeDeg float64) float64 {
	if longitudeDeg >= -180 && longitudeDeg <= 180 {
		return longitudeDeg
	}
	return math.Mod(math.Mod(longitudeDeg+180, 360)+360, 360) - 180
}

func radians(deg float64) float64 { return deg * math.Pi / 180 }

func degrees(rad float64) float64 { return rad * 180 / math.Pi }

// MetersFromSegment is how far a place is from the nearest point of the
// straight line between two others. Flat arithmetic, exact enough across an
// airport.
func (p *Point) MetersFromSegment(from, to Point) float64 {
	pointX, pointY := from.OffsetMeters(*p)
	endX, endY := from.OffsetMeters(to)
	lengthSquared := endX*endX + endY*endY
	if lengthSquared == 0 {
		return math.Hypot(pointX, pointY)
	}
	along := max(0, min(1, (pointX*endX+pointY*endY)/lengthSquared))
	return math.Hypot(pointX-along*endX, pointY-along*endY)
}
