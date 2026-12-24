package motion

import "math"

// Spherical-earth geometry, good to a fraction of a percent over a few hundred
// miles.

const (
	earthRadiusNM = 3440.065
	// MetresPerNM is a nautical mile in metres.
	MetresPerNM = 1852.0
)

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(r float64) float64   { return r * 180 / math.Pi }

// Wrap360 brings an angle into [0, 360).
func Wrap360(d float64) float64 {
	d = math.Mod(d, 360)
	if d < 0 {
		d += 360
	}
	return d
}

// AngleDiff is the signed shortest turn from a to b, in (-180, 180]: positive
// is a turn to the right.
func AngleDiff(a, b float64) float64 {
	d := math.Mod(b-a+540, 360) - 180
	if d == -180 {
		return 180
	}
	return d
}

// DistanceNM is the great-circle distance between two points.
func DistanceNM(a, b Point) float64 {
	phi1, phi2 := rad(a.LatitudeDeg), rad(b.LatitudeDeg)
	dphi, dlon := rad(b.LatitudeDeg-a.LatitudeDeg), rad(b.LongitudeDeg-a.LongitudeDeg)
	h := math.Sin(dphi/2)*math.Sin(dphi/2) + math.Cos(phi1)*math.Cos(phi2)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * earthRadiusNM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// BearingDeg is the initial true course from a to b.
func BearingDeg(a, b Point) float64 {
	return a.BearingTo(b)
}

// Destination is the point distNM along true course brgDeg from p.
func Destination(p Point, brgDeg, distNM float64) Point {
	return p.Destination(brgDeg, distNM)
}

// CrossTrackNM is how far p is from the great circle from a toward b:
// positive to the right of it, negative to the left.
func CrossTrackNM(a, b, p Point) float64 {
	d13 := DistanceNM(a, p) / earthRadiusNM
	th13, th12 := rad(BearingDeg(a, p)), rad(BearingDeg(a, b))
	return math.Asin(math.Sin(d13)*math.Sin(th13-th12)) * earthRadiusNM
}

// AlongTrackNM is how far along the course from a toward b the point abeam p
// is; negative where p is behind a.
func AlongTrackNM(a, b, p Point) float64 {
	d13 := DistanceNM(a, p) / earthRadiusNM
	dxt := CrossTrackNM(a, b, p) / earthRadiusNM
	along := math.Acos(math.Max(-1, math.Min(1, math.Cos(d13)/math.Cos(dxt)))) * earthRadiusNM
	if math.Abs(AngleDiff(BearingDeg(a, b), BearingDeg(a, p))) > 90 {
		return -along
	}
	return along
}
