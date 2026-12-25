package approach_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	approachChannel contract.FrequencyHz = 128175000
	towerChannel    contract.FrequencyHz = 118800000
)

const readbackWindow = 20 * time.Second

// observedAt is eight minutes before the harness clock, so the field's report
// is current.
var observedAt = time.Date(2026, 1, 1, 11, 52, 0, 0, time.UTC)

// cyow is Ottawa as the dataset describes it, procedures included: the ILS to
// 07, the RNAVs, and nothing at all to 14, which is what the real field
// publishes.
var cyow = contract.Airport{
	ICAO: "CYOW", Name: "Ottawa", City: "Ottawa",
	LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, ElevationFt: 374,
	TransitionAltitudeFt: 18000,
	Procedures: []contract.Procedure{
		// The RNAV is listed first, as CIFP lists them alphabetically by ident.
		{Kind: contract.ProcedureApproach, Ident: "R07-Z",
			Approach: contract.ApproachRNAV, Runways: []string{"07"}},
		{Kind: contract.ProcedureApproach, Ident: "I07",
			Approach: contract.ApproachILS, Runways: []string{"07"}},
		{Kind: contract.ProcedureApproach, Ident: "R25-Z",
			Approach: contract.ApproachRNAV, Runways: []string{"25"}},
		{Kind: contract.ProcedureSID, Ident: "CYOW4",
			Runways: []string{"07", "25"}, ClimbToFt: 780},
	},
}

func airports() contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if strings.ToUpper(strings.TrimSpace(icao)) != "CYOW" {
			return contract.Airport{}, false, nil
		}
		return cyow, true, nil
	})
}

func stations() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if strings.ToUpper(icao) != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: approachChannel},
		}, nil
	})
}

// vfr is a field a visual approach can be flown to: a broken layer well above
// the minimum and ten miles of visibility.
func vfr() contract.Weather {
	return reporting(contract.Observation{
		Station: "CYOW", ObservedAt: observedAt,
		Wind:             contract.Wind{DirectionDeg: 250, SpeedKts: 8},
		VisibilityMeters: 10000,
		Clouds:           []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 4500}},
	})
}

// marginal is a field below VFR: a seven hundred foot ceiling and two miles.
func marginal() contract.Weather {
	return reporting(contract.Observation{
		Station: "CYOW", ObservedAt: observedAt,
		VisibilityMeters: 3200,
		Clouds:           []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 700}},
	})
}

func reporting(observation contract.Observation) contract.Weather {
	return contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
		if strings.ToUpper(station) != "CYOW" {
			return contract.Observation{}, false, nil
		}
		return observation, true, nil
	})
}

// out puts the aircraft a distance and bearing from the field, pointing at it.
func out(miles, bearingDeg, altitudeFt float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: cyow.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg: cyow.LongitudeDeg +
			meters*math.Sin(radians)/(111320*math.Cos(cyow.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL:  altitudeFt,
		HeadingDeg:     math.Mod(bearingDeg+180, 360),
		GroundspeedKts: 180,
	}}
}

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

// ottawa is an Approach position working arrivals into CYOW in weather a
// visual approach can be flown in.
func ottawa(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, approach.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: vfr(),
	})
}

func working(t *testing.T, deps approach.Dependencies) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(approach.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL",
		FrequencyHz: approachChannel,
	})
	h.Tune(approachChannel)
	return h
}

func approachState(t *testing.T, h *scenario.Harness) approach.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state approach.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

// checkedIn runs the check-in, so the scenarios below start with an arrival
// this controller is working.
func checkedIn(t *testing.T, deps approach.Dependencies, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return checkedInSaying(t, deps, readbackVerdict{}, next...)
}

// checkedInSaying is checkedIn for a scenario about a readback the shared check
// did not accept.
func checkedInSaying(t *testing.T, deps approach.Dependencies, verdict readbackVerdict, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{readback: verdict, turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{
			"distance_nm": "15", "direction": "northeast", "altitude_ft": "8000", "runway": "25",
		},
	}}, next...)}
	deps.Model = model
	h := working(t, deps)
	h.World(out(15, 45, 8000))
	_, err := h.Pilot(context.Background(),
		"ottawa approach, one five miles northeast, descending eight thousand, landing runway two five")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Identified)
	return h
}

func arriving(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return arrivingSaying(t, readbackVerdict{}, next...)
}

func arrivingSaying(t *testing.T, verdict readbackVerdict, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return checkedInSaying(t, approach.Dependencies{
		Airports: airports(), Stations: stations(), Weather: vfr(),
	}, verdict, next...)
}
