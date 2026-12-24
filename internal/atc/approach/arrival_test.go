package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// pointAt is a fix where relativeTo would put an aircraft.
func pointAt(ident string, outboundNM, leftNM float64) contract.Fix {
	own := relativeTo(outboundNM, leftNM, 0, 0).Ownship
	return contract.Fix{Ident: ident, LatitudeDeg: own.LatitudeDeg, LongitudeDeg: own.LongitudeDeg}
}

// An arrival whose 08R branch ends at JOINX, and the ILS 08R with a
// transition that begins there: the shape of Chengdu's AKDK2E and ILS 20R.
func joiningArrival() (contract.Procedure, contract.Procedure, contract.Fixes) {
	fixes := map[string]contract.Fix{
		"ENTRY": pointAt("ENTRY", 35, 8),
		"MIDPT": pointAt("MIDPT", 22, 8),
		"JOINX": pointAt("JOINX", 14, 0),
	}
	star := contract.Procedure{
		Kind: contract.ProcedureSTAR, Ident: "TEST1A", Runways: []string{"08R"},
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
				{Fix: "ENTRY", Path: "IF"}, {Fix: "MIDPT", Path: "TF"},
			}},
			{Kind: contract.SegmentRunway, Transition: "RW08R", Runways: []string{"08R"}, Legs: []contract.ProcedureLeg{
				{Fix: "MIDPT", Path: "IF"}, {Fix: "JOINX", Path: "TF", AltitudeFt: 3000, AltitudeRule: "+"},
			}},
		},
	}
	ils := ils08R
	ils.Transitions = []string{"JOINX"}
	ils.Segments = append([]contract.ProcedureSegment{{
		Kind: contract.SegmentEnroute, Transition: "JOINX", Legs: []contract.ProcedureLeg{
			{Fix: "JOINX", Path: "IF", AltitudeFt: 3000, AltitudeRule: "+"},
			{Fix: "BUBUL", Path: "TF", AltitudeFt: 3000, AltitudeRule: "@"},
		},
	}}, ils08R.Segments...)
	return star, ils, contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := fixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
}

func arrivingOn(t *testing.T, route string, world contract.WorldView) *scenario.Harness {
	t.Helper()
	star, ils, fixes := joiningArrival()
	field := cyow
	field.Procedures = []contract.Procedure{ils, star}
	h := working(t, approach.Dependencies{
		Model: requestingTheILS(), Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "CYOW", Route: route}, true, nil
		}),
		Fixes: fixes,
	})
	h.World(world)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	return h
}

// Into Chengdu on AKDK2E, whose 20R branch flows into the ILS 20R's UU923
// transition, Approach vectored the aircraft at the sector altitude and turned
// it away from the field and back (A35). On an arrival that joins the
// approach, the approach is cleared from the arrival.
func TestAnArrivalThatJoinsTheApproachIsClearedFromIt(t *testing.T) {
	h := arrivingOn(t, "DCT ENTRY TEST1A", relativeTo(28, 8, 99, 9000))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, maintain three thousand until JOINX, cleared ILS runway zero eight right approach.",
		result.Transmission.Text)
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Nil(t, state.Vectoring, "nobody is vectored")
}

// Off the arrival's path, or filed on none, it is vectors as before.
func TestAnAircraftOffItsArrivalIsVectored(t *testing.T) {
	h := arrivingOn(t, "DCT ENTRY TEST1A", relativeTo(-10, 4, 250, 8000))
	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "vectors ILS runway zero eight right approach")

	filedNone := arrivingOn(t, "DCT ENTRY", relativeTo(28, 8, 99, 9000))
	result, err = filedNone.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "until JOINX")
}

// The arrival the centre cleared, where it is not the one filed: a centre
// assigns the arrival that serves the runway in use (C61), and into Chengdu
// the filed AKDK6K served 02 while the centre amended it to AKDK2E for 20L.
// Approach works from the arrival the aircraft is actually on.
func TestTheArrivalTheCentreClearedIsTheOneJoined(t *testing.T) {
	h := arrivingOn(t, "DCT ENTRY OTHER1B", relativeTo(28, 8, 99, 9000))
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleApproach,
		Payload: []byte(`{"callsign":"TEST123","arrival":"TEST1A","fromStation":"CZUL_CTR"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, "TEST1A", approachState(t, h).HandedArrival)

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, maintain three thousand until JOINX, cleared ILS runway zero eight right approach.",
		result.Transmission.Text, "joined from the arrival the centre cleared, not the one filed")
}
