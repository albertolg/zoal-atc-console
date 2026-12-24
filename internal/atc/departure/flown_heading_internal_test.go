package departure

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A departure climbs through the arrivals of the field it left. WS640, the
// B738 Approach descended AC122 into at Toronto, was level at 3,172 feet
// turning onto final.

// field is an airport with a known variation, which is what turns a vector's
// magnetic heading into the one the aircraft flies.
func headingModule(variationDeg float64) *Module {
	return New(Dependencies{Airports: contract.AirportsFunc(
		func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{
				ICAO: "CYYZ", LatitudeDeg: 43.68, LongitudeDeg: -79.63,
				MagneticVariationDeg: variationDeg, MagneticVariationKnown: true,
			}, true, nil
		})})
}

// A vector's heading is magnetic; the turn is checked on the true heading it
// will have the aircraft fly.
func TestAVectorIsCheckedOnTheHeadingItWillBeFlown(t *testing.T) {
	m := headingModule(-10) // ten degrees west
	input := contract.Input{Station: contract.StationView{Facility: "CYYZ"}}
	heading, known := m.flownHeading(context.Background(), input, Vector{HeadingDeg: 250})
	require.True(t, known)
	assert.InDelta(t, 240, heading, 0.01)
}

// A turn that would take the aircraft into traffic its present heading keeps
// clear of is not given. Northbound at 4,000, level, with another aircraft at
// the same altitude three and a half miles east of it, heading east and slower: straight on, the two
// draw apart; turned east onto 090, it overtakes inside three miles.
func TestATurnIntoTrafficIsNotGiven(t *testing.T) {
	m := headingModule(0)
	ownship := contract.AircraftState{
		LatitudeDeg: 43.70, LongitudeDeg: -79.60, AltitudeFtMSL: 4000,
		HeadingDeg: 0, GroundspeedKts: 250,
	}
	point := geo.At(ownship.LatitudeDeg, ownship.LongitudeDeg)
	east := point.Ahead(90, 420, 30*time.Second)
	traffic := contract.Track{
		ID: "1", Callsign: "WS640", LatitudeDeg: east.LatitudeDeg, LongitudeDeg: east.LongitudeDeg,
		AltitudeFtMSL: 4000, GroundTrackDeg: 90, GroundspeedKts: 150, FlightID: "participant",
	}
	input := contract.Input{
		Flight:  contract.FlightView{ID: "own"},
		Station: contract.StationView{Facility: "CYYZ"},
		World:   contract.WorldView{Ownship: ownship, Tracks: []contract.Track{traffic}},
	}
	state := State{Climb: &Climb{AltitudeFt: 4000}}

	assert.False(t, m.turnHolds(context.Background(), state, input, Vector{HeadingDeg: 90}),
		"turned east, it flies into the traffic")
	assert.True(t, m.turnHolds(context.Background(), state, input, Vector{HeadingDeg: 270}),
		"turned west, it is going away")
}
