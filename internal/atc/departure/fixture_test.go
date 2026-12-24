package departure_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	departureChannel contract.FrequencyHz = 128175000
	towerChannel     contract.FrequencyHz = 118800000
	centreChannel    contract.FrequencyHz = 132850000
)

// readbackWindow mirrors the package's own window, so a scenario can step past
// a deadline the controller set for itself.
const readbackWindow = 20 * time.Second

// The departure field, with the variation its own runway numbers imply.
//
// A heading is flown on the aeroplane's compass and the aeroplane is here, so
// this is the variation a vector out of Ottawa is computed with — not the
// destination's, which is what it used to be and is a different number over a
// long flight.
var cyow = contract.Airport{
	ICAO: "CYOW", Name: "Ottawa", City: "Ottawa",
	LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, ElevationFt: 374,
	TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
	MagneticVariationDeg: -13.5, MagneticVariationKnown: true,
}

func airports() contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if strings.ToUpper(strings.TrimSpace(icao)) != "CYOW" {
			return contract.Airport{}, false, nil
		}
		return cyow, true, nil
	})
}

// terminal is Ottawa's airspace as the published boundary describes it: the
// tower's own control zone at the field, a terminal area to 12,500 feet, and a
// centre above and around it.
//
// The control zone is the part this fixture used to be missing, and its absence
// hid a defect that every flight met. A tower's surface area contains an
// aircraft climbing out of it, so a departure checking in at two or three
// thousand feet is inside the zone in the air and was inside the terminal
// controller's own volume here. Anything asked about the aircraft's present
// surroundings therefore agreed with the answer the test wanted and disagreed
// with every real one.
//
// The limits are the published ones rather than round numbers: Ottawa's control
// zone is the surface to 3,000 feet and its terminal area is Class C to 12,500.
func terminal() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		miles := milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, latitude, longitude)
		if miles <= 7 && altitudeFt <= 3000 {
			return contract.StationView{
				ID: "CYOW_TWR", Facility: "CYOW", Name: "OTTAWA",
				Role: contract.RoleTower, FrequencyHz: towerChannel,
			}, true, nil
		}
		inside := miles <= 25
		if inside && altitudeFt <= 12500 {
			return contract.StationView{
				ID: "CYOW_TRACON", Facility: "CYOW", Name: "OTTAWA TERMINAL",
				Role: contract.RoleApproach, FrequencyHz: departureChannel,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// milesFrom is the test's own copy of the distance the controller measures, so
// a fixture that says "five miles out" actually is.
func milesFrom(fromLat, fromLon, toLat, toLon float64) float64 {
	meanLatitude := (fromLat + toLat) / 2 * math.Pi / 180
	east := (toLon - fromLon) * 111320 * math.Cos(meanLatitude)
	north := (toLat - fromLat) * 111320
	return math.Hypot(east, north) / 1852
}

// out puts the aircraft a distance and bearing from the field, at an altitude,
// pointing away from it.
func out(miles, bearingDeg, altitudeFt float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	latitude := cyow.LatitudeDeg + meters*math.Cos(radians)/111320
	longitude := cyow.LongitudeDeg +
		meters*math.Sin(radians)/(111320*math.Cos(cyow.LatitudeDeg*math.Pi/180))
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: longitude,
		AltitudeFtMSL: altitudeFt, HeadingDeg: bearingDeg, GroundspeedKts: 210,
	}}
}

// alongside puts another aircraft at a bearing and distance from the ownship,
// which is what a traffic advisory is measured from.
func alongside(view contract.WorldView, id string, bearingDeg, miles, altitudeFt float64) contract.WorldView {
	return scenario.Alongside(view, id, "C172", bearingDeg, miles, altitudeFt)
}

func judging(kind string, confidence float64, slots map[string]string) contract.LanguageModel {
	return scenario.Judging(kind, confidence, slots)
}

// judgementStub is one transmission as this role's judge reads it.
type judgementStub = scenario.Judgement

type speaking struct {
	turns []judgementStub
	spoke int
	// readback is what the shared readback check concludes for this scenario.
	// Unset means the pilot read it back correctly.
	readback readbackVerdict
}

func (s *speaking) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	return scenario.ReplyInTurn(request, s.turns, &s.spoke, s.readback)
}

// ottawa is a Departure position working CYOW's terminal area.
func ottawa(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, departure.Dependencies{
		Model: model, Airports: airports(), Airspace: terminal(),
	})
}

func working(t *testing.T, deps departure.Dependencies) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(departure.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE",
		FrequencyHz: departureChannel,
	})
	h.Tune(departureChannel)
	return h
}

func departureState(t *testing.T, h *scenario.Harness) departure.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state departure.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

// identified runs the check-in, so the scenarios below start with an aircraft
// this controller is actually working.
func identified(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return identifiedSaying(t, readbackVerdict{}, next...)
}

// identifiedSaying is identified for a scenario about a readback the shared
// check did not accept.
func identifiedSaying(t *testing.T, verdict readbackVerdict, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{readback: verdict, turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"},
	}}, next...)}
	h := ottawa(t, model)
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	return h
}

func towerHandoff(runway string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": runway, "callsign": "TEST123"})
	return contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleDeparture,
		Payload: payload,
	}
}
