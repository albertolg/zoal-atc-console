package departure_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverContact is UAL596 off 35L at Denver as it called Departure in kden/3 at minute
// 39.8, cleared "PLAIN two departure, HCT transition, climb via SID, expect flight level
// two niner zero", with an arrival to 34L, and with the two departures ahead of it held at
// 8,434 feet where held says so. AIRAC 2612 publishes PLAIN2 as DEN and the fixes after it, with no
// altitude; at gives its first fix one.
func denverContact(t *testing.T, runway string, atFt int, held bool) (*scenario.Harness, string) {
	t.Helper()
	denver := contract.Airport{
		ICAO: "KDEN", Name: "Denver Intl", Country: "USA United States",
		LatitudeDeg: 39.8617, LongitudeDeg: -104.6732, ElevationFt: 5434,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
		MagneticVariationDeg: 8, MagneticVariationKnown: true,
		Procedures: []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "PLAIN2",
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentRunway, Transition: "ALL", Legs: []contract.ProcedureLeg{{Fix: "DEN", Path: "IF"}}},
				{Kind: contract.SegmentEnroute, Transition: "HCT", Legs: []contract.ProcedureLeg{
					{Fix: "DEN", Path: "IF"}, {Fix: "EEONS", Path: "TF", AltitudeFt: atFt}, {Fix: "HCT", Path: "TF"}}},
			},
		}},
	}
	board := cleared("2255", 29000)
	board.strip.Facility, board.strip.IssuedBy, board.strip.DestinationICAO = "KDEN", "KDEN_DEL", "KDSM"
	board.strip.ClimbVia, board.strip.DepartureProcedure, board.strip.DepartureTransition = true, "PLAIN2", "HCT"
	station := contract.StationView{ID: "KDEN_DEP", Facility: "KDEN", Name: "DENVER DEPARTURE",
		Role: contract.RoleDeparture, FrequencyHz: departureChannel}
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{"altitude_ft": "29000"}), Strips: board,
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return denver, true, nil
		}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
			if altitudeFt <= 12000 {
				return station, true, nil
			}
			return contract.StationView{ID: "KZDV_CTR", Facility: "KZDV", Name: "DENVER",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
	})
	h.Station(station)
	view := contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 39.859851, LongitudeDeg: -104.660177,
		AltitudeFtMSL: 5840, GroundspeedKts: 183, HeadingDeg: 0.5, SquawkCode: 2255}}
	for _, other := range []struct {
		id                                  string
		latitude, longitude, ft, kts, track float64
	}{
		{"SWA1697", 39.904882, -104.701542, 8434, 250, 89},
		{"SWA1543", 39.844612, -104.582151, 8434, 250, 195},
		{"SWA1755", 39.72076, -104.698099, 7991, 170, 0.5},
	} {
		if other.ft == 8434 && !held {
			continue
		}
		view.Tracks = append(view.Tracks, contract.Track{ID: other.id, Callsign: other.id,
			LatitudeDeg: other.latitude, LongitudeDeg: other.longitude, AltitudeFtMSL: other.ft,
			GroundspeedKts: other.kts, GroundTrackDeg: math.Mod(other.track, 360)})
	}
	if runway != "" {
		handedUp(t, h, view, runway)
	}
	return h, checksIn(t, h, view)
}

// "Climb via SID" on a SID that names no altitude gives the pilot nothing to climb to.
// 53 departures at Denver flew level at 8,434 feet through the arrivals, 15 minutes at
// the median, because Departure took the climb to be the SID's.
func TestAClimbViaASIDThatNamesNoAltitudeIsClimbedByDeparture(t *testing.T) {
	h, said := denverContact(t, "35L", 0, false)
	assert.Contains(t, said, "climb and maintain one two thousand")
	if climb := departureState(t, h).Climb; assert.NotNil(t, climb) {
		assert.Equal(t, 12000, climb.AltitudeFt)
	}
}

// As it was, with two others already level at 8,434 feet: as much of the climb as is
// separated, below them, and the rest owed.
func TestTheClimbNotPublishedIsSeparatedFromTheOthers(t *testing.T) {
	h, said := denverContact(t, "35L", 0, true)
	assert.Contains(t, said, "climb and maintain seven thousand, expect higher")
	assert.Equal(t, 12000, departureState(t, h).WantedFt)
}

// Where the SID names one the climb is the SID's, and where the runway is not known
// Departure cannot tell.
func TestAClimbViaSIDKeepsThePublishedAltitudes(t *testing.T) {
	for name, c := range map[string]struct {
		runway string
		atFt   int
	}{"an altitude on the SID": {"35L", 10000}, "no runway": {"", 0}} {
		t.Run(name, func(t *testing.T) {
			h, said := denverContact(t, c.runway, c.atFt, false)
			assert.Contains(t, said, "radar contact")
			assert.NotContains(t, said, "climb and maintain")
			assert.Nil(t, departureState(t, h).Climb)
		})
	}
}
