package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The fictional PUSH field: two stands whose lead-ins end on neighbouring
// junctions of one taxiway, as Toronto's Ramp 248 and Gate 193 do on Delta
// Victor.
//
//	       Gate A          Gate B
//	         |               |
//	SW-------B------------- A ---- NE
//	         (75 m)
var pushPlaces = map[string][2]float64{
	"gatea": {45.0010, -75.0000},
	"gateb": {45.0010, -75.0010},
	"a":     {45.0000, -75.0000},
	"b":     {45.0000, -75.0010},
	"ne":    {45.0005, -74.9993},
	"sw":    {44.9995, -75.0030},
}

func pushNode(id string, kind contract.SurfaceNodeKind, name string) contract.SurfaceNode {
	at := pushPlaces[id]
	return contract.SurfaceNode{ID: "P_" + id, Kind: kind, Name: name, LatitudeDeg: at[0], LongitudeDeg: at[1]}
}

func pushField() contract.Surface {
	return contract.Surface{
		AirportID: "PUSH",
		Name:      "Push Test Field",
		Nodes: []contract.SurfaceNode{
			pushNode("gatea", contract.SurfaceParking, "Gate A"),
			pushNode("gateb", contract.SurfaceParking, "Gate B"),
			pushNode("a", contract.SurfaceTaxiway, ""),
			pushNode("b", contract.SurfaceTaxiway, ""),
			pushNode("ne", contract.SurfaceTaxiway, ""),
			pushNode("sw", contract.SurfaceTaxiway, ""),
		},
		Edges: []contract.SurfaceEdge{
			{From: "P_gatea", To: "P_a"},
			{From: "P_gateb", To: "P_b"},
			{From: "P_a", To: "P_b", Taxiway: "DV"},
			{From: "P_a", To: "P_ne", Taxiway: "DV"},
			{From: "P_b", To: "P_sw", Taxiway: "DV"},
		},
	}
}

func pushGround(t *testing.T, zones contract.SurfaceZones, flightID string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("pushback_request", 0.95, nil), Stations: stations(), Zones: zones,
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			if airport != "PUSH" {
				return contract.Surface{}, false, nil
			}
			return pushField(), true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: flightID, Callsign: "TEST" + flightID})
	h.Station(contract.StationView{ID: "PUSH_GND", Facility: "PUSH", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// parkedAt is an aircraft nose-in at a stand, facing north, its lead-in behind.
func parkedAt(stand string) contract.WorldView {
	at := pushPlaces[stand]
	return contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: at[0], LongitudeDeg: at[1], OnGround: true},
	}
}

// Into Toronto on 2 December FJO67M was pushed off Ramp 248 onto Delta Victor
// with its nose toward the next junction, and sixteen seconds later ROU1701
// was pushed off Gate 193 onto that junction. The two pushes held different
// pavement, so neither refused the other, and the two aircraft finished 40
// metres apart, each in the other's way, and never moved again. A push holds
// the junction its nose is pointed at as well as the pavement it is pushed
// over: that is where the aircraft goes next, and nobody else is put there.
func TestNoPushEndsOnTheJunctionAnotherPushIsFacing(t *testing.T) {
	ctx := context.Background()
	zones := newAuthority()

	first := pushGround(t, zones, "fjo67m")
	first.World(parkedAt("gatea"))
	pushed, err := first.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, pushed.Transmission)
	require.Contains(t, pushed.Transmission.Text, "push back approved, tail east",
		"pushed onto Delta Victor facing B, the junction Gate B's lead-in ends on")

	second := pushGround(t, zones, "rou1701")
	second.World(parkedAt("gateb"))
	held, err := second.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback", "not pushed into the first one's way")
	assert.Empty(t, zones.places("rou1701"))

	// The first one taxis, and its push's pavement goes back.
	require.NoError(t, zones.Release(ctx, "PUSH", "fjo67m"))
	approved, err := second.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved")
}
