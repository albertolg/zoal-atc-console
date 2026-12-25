package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The variation is the difference between a runway's true bearing and the
// magnetic one it is numbered with. Ottawa's 07/25 runs about 057 true, so the
// variation is about thirteen degrees west.
func TestVariationIsReadOffTheRunwayNumbers(t *testing.T) {
	ottawa := []contract.Runway{{Ends: []contract.RunwayEnd{
		{Ident: "07", LatitudeDeg: 45.3103, LongitudeDeg: -75.6903},
		{Ident: "25", LatitudeDeg: 45.3306, LongitudeDeg: -75.6519},
	}}}

	variation, known := contract.MagneticVariation(ottawa)
	require.True(t, known)
	assert.InDelta(t, -13, variation, 6,
		"west of true, and within the five degrees a rounded ident can pin it to")
}

// One ident is rounded to ten degrees, so every end of every runway is
// averaged.
func TestEveryRunwayEndIsAveraged(t *testing.T) {
	field := []contract.Runway{
		{Ends: []contract.RunwayEnd{
			{Ident: "09", LatitudeDeg: 45.0, LongitudeDeg: -75.0},
			{Ident: "27", LatitudeDeg: 45.0, LongitudeDeg: -74.9},
		}},
		{Ends: []contract.RunwayEnd{
			{Ident: "18", LatitudeDeg: 45.05, LongitudeDeg: -75.0},
			{Ident: "36", LatitudeDeg: 44.95, LongitudeDeg: -75.0},
		}},
	}

	variation, known := contract.MagneticVariation(field)
	require.True(t, known)
	// These runways run on true headings that match their numbers, so the
	// variation is about zero.
	assert.InDelta(t, 0, variation, 2)
}

// Zero is a real variation, so a field with nothing to read it from answers
// unknown rather than zero.
func TestAFieldWithNoUsableRunwaySaysSo(t *testing.T) {
	for name, runways := range map[string][]contract.Runway{
		"no runways":     nil,
		"one end only":   {{Ends: []contract.RunwayEnd{{Ident: "07"}}}},
		"no coordinates": {{Ends: []contract.RunwayEnd{{Ident: "07"}, {Ident: "25"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, known := contract.MagneticVariation(runways)
			assert.False(t, known)
		})
	}
}

// A heading is said as 001 to 360, never zero.
func TestAHeadingIsAlwaysBetweenOneAndThreeSixty(t *testing.T) {
	assert.Equal(t, 360, contract.SpokenHeadingDegrees(0))
	assert.Equal(t, 360, contract.SpokenHeadingDegrees(360))
	assert.Equal(t, 1, contract.SpokenHeadingDegrees(1))
	assert.Equal(t, 90, contract.SpokenHeadingDegrees(90.4))
	assert.Equal(t, 350, contract.SpokenHeadingDegrees(-10),
		"a course turned west through north is still a heading")
}

func TestBearingRunsClockwiseFromNorth(t *testing.T) {
	point := geo.At(45, -75)
	assert.InDelta(t, 0, point.BearingTo(geo.At(46, -75)), 0.5, "north")
	assert.InDelta(t, 180, point.BearingTo(geo.At(44, -75)), 0.5, "south")
	assert.InDelta(t, 90, point.BearingTo(geo.At(45, -74)), 1, "east")
	assert.InDelta(t, 270, point.BearingTo(geo.At(45, -76)), 1, "west")
}

// Painted 01 and running 355 true is fifteen degrees west, not 345 east, so the
// difference has to be taken the short way round before it is averaged.
func TestARunwayAcrossNorthIsReadTheShortWayRound(t *testing.T) {
	field := []contract.Runway{{Ends: []contract.RunwayEnd{
		// Painted 01 and running about 355 true; the far end is painted 19 and
		// runs about 175. Both ends give fifteen west.
		{Ident: "01", LatitudeDeg: 45.0000, LongitudeDeg: -75.0000},
		{Ident: "19", LatitudeDeg: 45.1110, LongitudeDeg: -75.0137},
	}}}

	variation, known := contract.MagneticVariation(field)
	require.True(t, known)
	assert.InDelta(t, -15, variation, 0.5)
}

// A number that is not a runway is dropped rather than averaged in.
func TestANumberThatIsNotARunwayIsNotAVariation(t *testing.T) {
	for _, ident := range []string{"00", "37", "40", "CLOSED", "the active"} {
		t.Run("an end painted "+ident, func(t *testing.T) {
			_, known := contract.MagneticVariation([]contract.Runway{
				{Ends: []contract.RunwayEnd{
					{Ident: ident, LatitudeDeg: 45.5, LongitudeDeg: -75.0},
					{Ident: ident, LatitudeDeg: 45.5, LongitudeDeg: -74.9},
				}},
			})
			assert.False(t, known,
				"both ends are painted a number no runway carries")
		})
	}

	// A garbage end beside a real one is dropped, and the real one still answers.
	variation, known := contract.MagneticVariation([]contract.Runway{
		{Ends: []contract.RunwayEnd{
			{Ident: "09", LatitudeDeg: 45.0, LongitudeDeg: -75.0},
			{Ident: "27", LatitudeDeg: 45.0, LongitudeDeg: -74.9},
		}},
		{Ends: []contract.RunwayEnd{
			{Ident: "99", LatitudeDeg: 45.5, LongitudeDeg: -75.0},
			{Ident: "99", LatitudeDeg: 45.6, LongitudeDeg: -75.0},
		}},
	})
	require.True(t, known)
	assert.InDelta(t, 0, variation, 2)
}
