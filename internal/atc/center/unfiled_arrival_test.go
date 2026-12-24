package center_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// sanyaFixes are the entry points and fixes of Sanya's arrivals, where the
// installation's earth_fix.dat puts them.
var sanyaFixes = map[string]contract.Fix{
	"KAGUK": {Ident: "KAGUK", LatitudeDeg: 17.669722, LongitudeDeg: 109.165},
	"AGEGI": {Ident: "AGEGI", LatitudeDeg: 17.912194, LongitudeDeg: 109.164722},
	"SY464": {Ident: "SY464", LatitudeDeg: 18.156778, LongitudeDeg: 109.070028},
	"SY462": {Ident: "SY462", LatitudeDeg: 18.256167, LongitudeDeg: 109.055722},
	"DABUB": {Ident: "DABUB", LatitudeDeg: 19.519722, LongitudeDeg: 109.193333},
	"UPRIS": {Ident: "UPRIS", LatitudeDeg: 19.25, LongitudeDeg: 109.769167},
	"SY468": {Ident: "SY468", LatitudeDeg: 18.206889, LongitudeDeg: 109.374722},
	"SY463": {Ident: "SY463", LatitudeDeg: 18.182694, LongitudeDeg: 109.19},
}

// starTo is an arrival published as one runway transition, the way Sanya's
// CIFP writes its arrivals.
func starTo(ident, runway string, legs ...contract.ProcedureLeg) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSTAR, Ident: ident, Runways: []string{runway},
		Segments: []contract.ProcedureSegment{{
			Kind: contract.SegmentRunway, Transition: "RW" + runway, Runways: []string{runway}, Legs: legs,
		}},
	}
}

// sanya publishes an arrival from the south (KAGU), the north (DABU) and the
// north-east (UPRS) onto runway 08, and the south one onto 26. The altitude at
// AGEGI is the test's, so the arrival has something to descend via.
var sanya = contract.Airport{
	ICAO: "ZJSY", Name: "Sanya Phoenix Intl", Country: "CHN China",
	LatitudeDeg: 18.301667, LongitudeDeg: 109.413333,
	Procedures: []contract.Procedure{
		starTo("KAGU1A", "08",
			contract.ProcedureLeg{Fix: "KAGUK", Path: "IF"},
			contract.ProcedureLeg{Fix: "AGEGI", Path: "TF", AltitudeFt: 9000, AltitudeRule: "-"},
			contract.ProcedureLeg{Fix: "SY464", Path: "TF"},
			contract.ProcedureLeg{Fix: "SY462", Path: "TF"}),
		starTo("KAGU7H", "26",
			contract.ProcedureLeg{Fix: "KAGUK", Path: "IF"},
			contract.ProcedureLeg{Fix: "AGEGI", Path: "TF", AltitudeFt: 9000, AltitudeRule: "-"}),
		starTo("DABU1A", "08",
			contract.ProcedureLeg{Fix: "DABUB", Path: "IF"},
			contract.ProcedureLeg{Fix: "SY468", Path: "TF"},
			contract.ProcedureLeg{Fix: "SY463", Path: "TF"}),
		starTo("UPRS1A", "08",
			contract.ProcedureLeg{Fix: "UPRIS", Path: "IF"},
			contract.ProcedureLeg{Fix: "SY468", Path: "TF"},
			contract.ProcedureLeg{Fix: "SY463", Path: "TF"}),
	},
}

// fromLenko is CCA858 coming up from the south-east toward LENKO at FL380,
// 140 miles from Sanya.
var fromLenko = contract.WorldView{Ownship: contract.AircraftState{
	LatitudeDeg: 16.6, LongitudeDeg: 111.1, AltitudeFtMSL: 38000, HeadingDeg: 315, GroundspeedKts: 470,
}}

func intoSanya(t *testing.T, runway string, field contract.Airport, world contract.WorldView) *scenario.Harness {
	t.Helper()
	deps := center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "ZJSA_CTR", Facility: "ZJSA", Name: "SANYA",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "YSSY", Callsign: "TEST123", IFR: true,
			DestinationICAO: "ZJSY", Route: "TEGID DCT PANDI DCT DONDA DCT LENKO DCT", AltitudeFt: 38000,
			SquawkCode: "1621", ClearanceID: "cx-1", IssuedBy: "YSSY_DEL",
		}},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, icao == "ZJSY", nil
		}),
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := sanyaFixes[strings.ToUpper(ident)]
			return fix, found, nil
		}),
	}
	if runway != "" {
		deps.Field = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		})
	}
	h, err := scenario.New(center.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "ZJSA_CTR", Facility: "ZJSA", Name: "SANYA", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), "Sanya control, test one two three, flight level three eight zero")
	require.NoError(t, err)
	return h
}

// CCA858 filed "… DONDA DCT LENKO DCT" into Sanya, which publishes arrivals
// from three entry points. Center said nothing about the route and handed the
// aircraft to Approach pointed at the middle of the airport. A centre assigns
// the arrival for the runway in use from the entry point nearest the line the
// aircraft is on (FAA JO 7110.65 4-7-1), and routes it there.
func TestAnAircraftThatFiledNoArrivalIsRoutedOntoOne(t *testing.T) {
	h := intoSanya(t, "08", sanya, fromLenko)
	said := observed(t, h, fromLenko)
	require.NotNil(t, said)
	assert.Equal(t, "TEST123, cleared direct KAGUK, KAGU1A arrival, landing east.", said.Text)
	state := centerState(t, h)
	assert.Equal(t, "KAGU1A", state.Arrival)
	assert.Equal(t, "KAGUK", state.ArrivalVia)
}

// The arrival is chosen for the runway: landing 26, the one from KAGUK that
// serves 26.
func TestAnUnfiledArrivalServesTheRunwayInUse(t *testing.T) {
	h := intoSanya(t, "26", sanya, fromLenko)
	said := observed(t, h, fromLenko)
	require.NotNil(t, said)
	assert.Equal(t, "TEST123, cleared direct KAGUK, KAGU7H arrival, landing west.", said.Text)
}

// An arrival is chosen for a runway, and with no runway known nothing is
// chosen.
func TestNoArrivalIsAssignedWithoutARunwayInUse(t *testing.T) {
	h := intoSanya(t, "", sanya, fromLenko)
	said := observed(t, h, fromLenko)
	if said != nil {
		assert.NotContains(t, said.Text, "arrival")
	}
	assert.Empty(t, centerState(t, h).Arrival)
}

// Every entry point a long way round: the terminal controller's vectors are
// the shorter way in, and no arrival is assigned.
func TestNoArrivalIsAssignedALongWayRound(t *testing.T) {
	southOnly := sanya
	southOnly.Procedures = sanya.Procedures[:2]
	fromTheNorth := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 20.3, LongitudeDeg: 109.4, AltitudeFtMSL: 38000, HeadingDeg: 180, GroundspeedKts: 470,
	}}
	h := intoSanya(t, "08", southOnly, fromTheNorth)
	said := observed(t, h, fromTheNorth)
	if said != nil {
		assert.NotContains(t, said.Text, "arrival")
	}
	assert.Empty(t, centerState(t, h).Arrival)
}

// An arrival the aircraft did not file is a route before it is a descent: met
// first where its altitudes are already due, the route is said, and "descend
// via" after it, naming the same arrival.
func TestAnUnfiledArrivalIsRoutedBeforeItIsDescendedVia(t *testing.T) {
	near := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 17.2, LongitudeDeg: 110.1, AltitudeFtMSL: 38000, HeadingDeg: 290, GroundspeedKts: 470,
	}}
	h := intoSanya(t, "08", sanya, near)
	first := observed(t, h, near)
	require.NotNil(t, first)
	assert.Equal(t, "TEST123, cleared direct KAGUK, KAGU1A arrival, landing east.", first.Text)
	_, err := h.Pilot(context.Background(), "cleared direct KAGUK, KAGU1A arrival, test one two three")
	require.NoError(t, err)
	second := observed(t, h, near)
	require.NotNil(t, second)
	assert.Equal(t, "TEST123, descend via the KAGU1A arrival, landing east.", second.Text)
	assert.Equal(t, "KAGUK", centerState(t, h).ArrivalVia)
}
