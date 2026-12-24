package contract_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Boise publishes 6,500 feet over the Snake River plain and 9,500 over the
// mountains to the northeast, around its VOR. The bearings are the ones to the
// centre: an aircraft northeast of the VOR is on a bearing of about 225 to it.
func boise() contract.Airport {
	return contract.Airport{
		ICAO: "KBOI", MagneticVariationDeg: 12, MagneticVariationKnown: true,
		SafeAltitudes: []contract.SafeAltitude{{
			CentreLatitudeDeg: 43.55, CentreLongitudeDeg: -116.19, Magnetic: true,
			Sectors: []contract.SafeSector{
				{FromBearingDeg: 310, RadiusNM: 25, AltitudeFt: 6500},
				{FromBearingDeg: 120, RadiusNM: 25, AltitudeFt: 9500},
			},
		}},
	}
}

func offset(lat, lon, bearingDeg, nm float64) (float64, float64) {
	radians := bearingDeg * math.Pi / 180
	return lat + nm*math.Cos(radians)/60, lon + nm*math.Sin(radians)/(60*math.Cos(lat*math.Pi/180))
}

func TestTheSectorIsTheOneTheBearingToTheCentreFallsIn(t *testing.T) {
	field := boise()

	lat, lon := offset(43.55, -116.19, 45, 10)
	feet, inside := field.SafeAltitudeAt(lat, lon)
	assert.True(t, inside)
	assert.Equal(t, 9500, feet, "northeast, over the mountains")

	lat, lon = offset(43.55, -116.19, 225, 10)
	feet, inside = field.SafeAltitudeAt(lat, lon)
	assert.True(t, inside)
	assert.Equal(t, 6500, feet, "southwest, over the plain")
}

func TestOutsideEveryCircleIsTheHighestSectorAndSaysSo(t *testing.T) {
	lat, lon := offset(43.55, -116.19, 225, 40)
	field := boise()
	feet, inside := field.SafeAltitudeAt(lat, lon)
	assert.False(t, inside)
	assert.Equal(t, 9500, feet)
}

func TestAFieldPublishingNothingHasNoFloor(t *testing.T) {
	feet, inside := (&contract.Airport{ICAO: "XXXX"}).SafeAltitudeAt(45, -75)
	assert.False(t, inside)
	assert.Zero(t, feet)
}
