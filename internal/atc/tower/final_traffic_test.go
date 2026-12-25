package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// klax is the north complex at Los Angeles: two runways 217 metres apart.
func klax() contract.Surface {
	return contract.Surface{AirportID: "KLAX", Name: "Los Angeles Intl", Runways: []contract.Runway{
		{Ends: []contract.RunwayEnd{
			{Ident: "06L", LatitudeDeg: 33.9491219, LongitudeDeg: -118.4311778},
			{Ident: "24R", LatitudeDeg: 33.9521084, LongitudeDeg: -118.4020177},
		}, WidthFt: 150},
		{Ends: []contract.RunwayEnd{
			{Ident: "06R", LatitudeDeg: 33.9468264, LongitudeDeg: -118.4346837},
			{Ident: "24L", LatitudeDeg: 33.9504647, LongitudeDeg: -118.3991176},
		}, WidthFt: 150},
	}}
}

// losAngeles is Tower at Los Angeles, with this much visibility reported.
func losAngeles(t *testing.T, visibilityMeters int, runway, intent string) (*authority, func(contract.WorldView) string) {
	t.Helper()
	runways := newAuthority()
	h := working(t, "KLAX", "KLAX_TWR", tower.Dependencies{
		Model: judging(intent, 0.95, map[string]string{"runway": runway, "request": "full_stop"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return klax(), true, nil
		}),
		Runways: runways, Stations: stations(),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KLAX", ElevationFt: 128}, true, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
			return contract.Observation{Station: station, ObservedAt: observedAt, VisibilityMeters: visibilityMeters,
				Wind: contract.Wind{DirectionDeg: 250, SpeedKts: 8}}, true, nil
		}),
	})
	return runways, func(view contract.WorldView) string {
		result, err := h.World(view).Pilot(context.Background(), "los angeles tower, test one two three")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		return result.Transmission.Text
	}
}

// inbound adds an airliner flying west at a place over the Los Angeles finals.
func inbound(view contract.WorldView, latitude, longitude, altitudeFt float64) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "SKW3743", Callsign: "SKW3743", AircraftType: "E75L", Class: contract.TrackParticipant,
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt,
		GroundTrackDeg: 263, GroundspeedKts: 140, Motion: contract.MotionMoving,
	})
	return view
}

// holdingShortOf24L is an aircraft at the hold line of 24L.
func holdingShortOf24L() contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 33.9495, LongitudeDeg: -118.4000, OnGround: true,
	}}
}

// An arrival two miles from 24R does not hold a departure on 24L beside it, in
// weather good enough to see. A departure at Los Angeles waited almost
// four minutes for two arrivals to the other runway.
func TestAnArrivalToTheParallelDoesNotHoldADeparture(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24L", "departure_request")
	assert.Contains(t, ask(inbound(holdingShortOf24L(), 33.9562, -118.3622, 800)), "cleared for takeoff")
}

// The two are too close together to be used at once when nobody can see.
func TestAnArrivalToTheParallelHoldsADepartureInPoorVisibility(t *testing.T) {
	_, ask := losAngeles(t, 1600, "24L", "departure_request")
	assert.Contains(t, ask(inbound(holdingShortOf24L(), 33.9562, -118.3622, 800)), "hold short of runway two four left")
}

// An arrival to 24L itself still holds it.
func TestAnArrivalToTheSameRunwayStillHoldsADeparture(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24L", "departure_request")
	assert.Contains(t, ask(inbound(holdingShortOf24L(), 33.9545, -118.3593, 800)), "hold short of runway two four left")
}

// An aircraft lined up with the runway at 13,000 feet is not landing on it.
func TestTrafficPassingHighOverTheFinalDoesNotHoldADeparture(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24L", "departure_request")
	assert.Contains(t, ask(inbound(holdingShortOf24L(), 33.9545, -118.3593, 13000)), "cleared for takeoff")
}

// Of two on parallel finals, neither is number two to the other.
func TestAnArrivalToTheParallelIsNotLandingAhead(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24R", "inbound_report")
	own := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 33.9572, LongitudeDeg: -118.3522, AltitudeFtMSL: 1000, GroundspeedKts: 140,
	}}
	assert.Contains(t, ask(inbound(own, 33.9545, -118.3593, 800)), "cleared to land")
}

// An aircraft at the next entry along the runway, 80 metres away and a little
// nearer the runway, is not ahead in this one's line. A departure waited behind
// everyone who came to that entry.
func TestAnAircraftAtTheNextEntryIsNotAheadInTheLine(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24L", "departure_request")
	view := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 33.949114, LongitudeDeg: -118.401521, OnGround: true,
	}}
	view.Tracks = []contract.Track{{
		ID: "N77NG", Callsign: "N77NG", Class: contract.TrackParticipant, OnGround: true, Motion: contract.MotionStopped,
		LatitudeDeg: 33.949431, LongitudeDeg: -118.400716, AltitudeFtMSL: 125,
	}}
	assert.Contains(t, ask(view), "cleared for takeoff")
}

// One in front of it on the same taxiway still is.
func TestAnAircraftAheadOnTheSameTaxiwayGoesFirst(t *testing.T) {
	_, ask := losAngeles(t, 10000, "24L", "departure_request")
	view := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 33.948826, LongitudeDeg: -118.400882, OnGround: true,
	}}
	view.Tracks = []contract.Track{{
		ID: "N77NG", Callsign: "N77NG", Class: contract.TrackParticipant, OnGround: true, Motion: contract.MotionStopped,
		LatitudeDeg: 33.949431, LongitudeDeg: -118.400716, AltitudeFtMSL: 125,
	}}
	assert.Contains(t, ask(view), "hold short of runway two four left, traffic departing")
}
