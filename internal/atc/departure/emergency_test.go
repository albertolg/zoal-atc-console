package departure_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Mayday on departure: what is wrong and what they want (FAA JO 7110.65
// 10-2-1), and nothing they say afterwards stood by.
func TestADepartureMaydayIsAnswered(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "distress", Confidence: 0.96},
		judgementStub{Intent: "unknown", Confidence: 0.9},
	)
	result, err := h.Pilot(context.Background(), "mayday mayday, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say nature of emergency and intentions.", result.Transmission.Text)
	require.NotNil(t, departureState(t, h).Emergency)

	later, err := h.Pilot(context.Background(), "we are working the problem")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Equal(t, "TEST123, roger, say intentions.", later.Transmission.Text)
}

// The return to land goes to the controller who can land them, told it is an
// emergency.
func TestADepartureInAnEmergencyReturningIsHandedToApproach(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}},
		{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
		{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: airports(), Airspace: terminal(),
		Stations: contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
			return []contract.StationView{
				{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: 118800000},
				{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 135150000},
			}, nil
		}),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)

	declared, err := h.Pilot(context.Background(), "mayday mayday, engine failure")
	require.NoError(t, err)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", declared.Transmission.Text)

	back, err := h.Pilot(context.Background(), "request return to land runway two five")
	require.NoError(t, err)
	require.NotNil(t, back.Transmission)
	assert.Equal(t, "TEST123, roger, cleared direct Ottawa airport, six o'clock, four miles, "+
		"contact Approach one three five point one five.", back.Transmission.Text)
	require.Len(t, back.Coordination, 1)
	assert.Equal(t, contract.RoleApproach, back.Coordination[0].To)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(back.Coordination[0].Payload, &payload))
	assert.Equal(t, "distress", payload["emergency"])
	assert.Equal(t, "engine failure", payload["problem"])
}

// 7700 is asked about once (10-2-5e).
func TestADepartureSquawkingEmergencyIsAsked(t *testing.T) {
	h := identified(t)
	world := out(6, 45, 4000)
	world.Ownship.SquawkCode = 7700
	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "squawking emergency")
}

// gatineau is a field close to Ottawa with a tower, and no approach control.
var gatineau = contract.Airport{ICAO: "CYND", Name: "Gatineau-Ottawa Executive", City: "Gatineau",
	LatitudeDeg: 45.5217, LongitudeDeg: -75.5636,
	Procedures: []contract.Procedure{{Kind: contract.ProcedureApproach}}}

// inDistress is a departure four miles out that has just declared, with both
// fields and their runways known.
func inDistress(t *testing.T, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return inDistressHeardBy(t, &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}}}, turns...)})
}

func inDistressHeardBy(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model: model, Airspace: terminal(),
		Airports: contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
			if icao == "CYND" {
				return gatineau, true, nil
			}
			return airports().Airport(ctx, icao)
		}),
		Nearby: contract.NearbyAirportsFunc(func(context.Context, geo.Point, float64) ([]contract.NearbyAirport, error) {
			return []contract.NearbyAirport{{ICAO: "CYND", Name: gatineau.Name, DistanceNM: 9}}, nil
		}),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, icao string) (contract.Surface, bool, error) {
			return contract.Surface{Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				{Ident: "09", LatitudeDeg: 45.52, LongitudeDeg: -75.58}, {Ident: "27", LatitudeDeg: 45.52, LongitudeDeg: -75.55},
			}}}}, icao == "CYND", nil
		}),
		Stations: contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
			if icao == "CYND" {
				return []contract.StationView{{ID: "CYND_TWR", Facility: "CYND", Name: "Gatineau Tower",
					Role: contract.RoleTower, FrequencyHz: 122300000}}, nil
			}
			return []contract.StationView{{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 135150000}}, nil
		}),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)
	return h
}

// A field named goes to that field's controller, never to this one's Approach
// (#1389).
func TestADepartureMaydayNamingAnotherFieldIsSentThere(t *testing.T) {
	for _, airport := range []string{"CYND", "Gatineau"} {
		h := inDistress(t, judgementStub{Intent: "distress", Confidence: 0.96,
			Slots: map[string]string{"problem": "engine failure", "airport": airport}})
		result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, landing Gatineau")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, "roger mayday, cleared direct Gatineau airport", airport)
		assert.Contains(t, result.Transmission.Text, "contact Gatineau Tower one two two point three", airport)
		require.NotEmpty(t, result.Coordination)
		assert.Equal(t, "CYND_TWR", result.Coordination[0].StationID)
	}
}

// A field this position cannot place is asked for, never replaced by its own.
func TestADepartureMaydayToAFieldItCannotPlaceAsksForIt(t *testing.T) {
	h := inDistress(t, judgementStub{Intent: "distress", Confidence: 0.96,
		Slots: map[string]string{"airport": "Timbuktu"}})
	result, err := h.Pilot(context.Background(), "mayday mayday, landing Timbuktu")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, say airport.", result.Transmission.Text)
	assert.Empty(t, result.Coordination)
}

// With no field named, the nearest that can take the aircraft is offered, and
// taking it goes there (#1387).
func TestADepartureMaydayIsOfferedTheNearestField(t *testing.T) {
	h := inDistress(t,
		judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
		judgementStub{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"airport": "CYND"}})
	offered, err := h.Pilot(context.Background(), "mayday mayday, engine failure")
	require.NoError(t, err)
	require.NotNil(t, offered.Transmission)
	assert.Contains(t, offered.Transmission.Text, "roger mayday, nearest suitable airport is Gatineau airport")
	assert.Contains(t, offered.Transmission.Text, "say intentions.")
	assert.Equal(t, "CYND", departureState(t, h).Emergency.Offered)
	assert.Empty(t, offered.Coordination, "an offer sends nobody anywhere")

	taken, err := h.Pilot(context.Background(), "affirm, we'll take that")
	require.NoError(t, err)
	require.NotNil(t, taken.Transmission)
	assert.Contains(t, taken.Transmission.Text, "cleared direct Gatineau airport")
}

// Too far from a field's tower to be heard there, the aircraft is sent and
// kept, and handed over when it is close enough.
func TestADepartureMaydayIsHandedOverOnceItsFieldCanHearIt(t *testing.T) {
	h := inDistress(t, judgementStub{Intent: "distress", Confidence: 0.96,
		Slots: map[string]string{"problem": "engine failure", "airport": "CYND"}})
	h.World(out(18, 225, 4000))
	sent, err := h.Pilot(context.Background(), "mayday mayday, engine failure, landing Gatineau")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "cleared direct Gatineau airport")
	assert.NotContains(t, sent.Transmission.Text, "contact")
	assert.Empty(t, sent.Coordination)

	closer, err := h.World(out(4, 45, 3500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, closer.Transmission)
	assert.Contains(t, closer.Transmission.Text, "contact Gatineau Tower")
	require.NotEmpty(t, closer.Coordination)
	assert.Equal(t, "CYND_TWR", closer.Coordination[0].StationID)
	assert.Contains(t, string(closer.Coordination[0].Payload), `"emergencyAirport":"CYND"`)
}
