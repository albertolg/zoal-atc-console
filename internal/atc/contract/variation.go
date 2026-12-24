package contract

import (
	"context"
	"math"
	"strconv"
)

// MagneticVariation is how far the local magnetic north is from true north at
// an airport, derived from the airport's own runways.
//
// A runway's number is its magnetic bearing rounded to the nearest ten degrees,
// and its two thresholds are published positions, so the difference between the
// bearing the concrete actually runs and the bearing painted on it is the local
// variation. That is the field's own answer rather than a model of the earth's
// field, which is the right kind of answer for this console: it is what the
// people who painted the numbers measured.
//
// The price is precision. An ident is rounded to ten degrees, so one runway end
// pins the variation only to within five, and every end of every runway is
// averaged to bring that down. It is accurate enough for a heading, which is
// issued and flown to about that, and it is not accurate enough for anything
// that needs a bearing to the degree. Nothing here should be used for one.
//
// The second return is false for a field with no runway this can be read from,
// and a caller with no variation must say so rather than treat true as
// magnetic: at Ottawa that is thirteen degrees of turn.
func MagneticVariation(runways []Runway) (float64, bool) {
	total, samples := 0.0, 0
	for _, runway := range runways {
		if len(runway.Ends) != 2 {
			continue
		}
		for index, end := range runway.Ends {
			other := runway.Ends[1-index]
			painted, marked := paintedBearing(end.Ident)
			if !marked {
				continue
			}
			if end.LatitudeDeg == other.LatitudeDeg && end.LongitudeDeg == other.LongitudeDeg {
				continue
			}
			endPosition := end.Position()
			actual := endPosition.BearingTo(other.Position())
			total += normalizeBearing(actual - painted)
			samples++
		}
	}
	if samples == 0 {
		return 0, false
	}
	return total / float64(samples), true
}

// paintedBearing is the magnetic bearing a runway ident stands for: "07" is
// seventy degrees, "31L" is three hundred and ten.
func paintedBearing(ident string) (float64, bool) {
	normalized := NormalizeRunway(ident)
	if len(normalized) < 2 {
		return 0, false
	}
	number, err := strconv.Atoi(normalized[:2])
	if err != nil || number < 1 || number > 36 {
		return 0, false
	}
	return float64(number) * 10, true
}

// normalizeBearing folds a difference of two bearings into -180..180, so a
// variation either side of north averages as the small number it is rather than
// as three hundred and something.
func normalizeBearing(degrees float64) float64 {
	for degrees > 180 {
		degrees -= 360
	}
	for degrees < -180 {
		degrees += 360
	}
	return degrees
}

func radians(degrees float64) float64 { return degrees * math.Pi / 180 }
func degrees(radians float64) float64 { return radians * 180 / math.Pi }

// SpokenHeadingDegrees is a magnetic heading said the way it is flown: 001 to
// 360, never zero.
func SpokenHeadingDegrees(magnetic float64) int {
	heading := int(math.Round(math.Mod(magnetic+360, 360)))
	if heading <= 0 {
		heading += 360
	}
	return heading
}

// Declination answers the magnetic variation at any point, east-positive: a
// published model rather than a field's runways, so it answers enroute and
// over the ocean, and to the degree. found is false where none is installed,
// and a caller then keeps to what it can say without one.
type Declination interface {
	Variation(ctx context.Context, latitudeDeg, longitudeDeg float64) (variationDeg float64, found bool, err error)
}

// DeclinationFunc adapts a function to the port.
type DeclinationFunc func(ctx context.Context, latitudeDeg, longitudeDeg float64) (float64, bool, error)

func (f DeclinationFunc) Variation(ctx context.Context, latitudeDeg, longitudeDeg float64) (float64, bool, error) {
	return f(ctx, latitudeDeg, longitudeDeg)
}
