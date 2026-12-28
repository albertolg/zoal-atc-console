package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// pushPlaces are positions on the fictional PUSH field: two stands whose
// lead-ins end on neighbouring junctions of one taxiway.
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

// A push holds the junction its nose will point at as well as the pavement it
// is pushed over, because that is where the aircraft goes next. Otherwise a
// second push onto that junction would leave the two aircraft blocking each
// other.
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
	assert.NotEmpty(t, zones.placesAt("PUSH", "fjo67m"))
	assert.Empty(t, zones.placesAt("PUSH", "rou1701"), "a held push takes no pavement")

	// The first aircraft taxis, and its push's pavement is released.
	require.NoError(t, zones.Release(ctx, "PUSH", "fjo67m"))
	approved, err := second.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved")
}

// At a simulated O'Hare a pushed aircraft waited longer for its taxi than its
// pavement was held for, and another was sent up behind it. Neither could go.
func TestAPushedAircraftKeepsItsPavementWhileItWaitsForItsTaxi(t *testing.T) {
	zones := newAuthority()
	h := pushGround(t, zones, "1")
	place := pushPlaces["gatea"]
	world := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: place[0], LongitudeDeg: place[1], OnGround: true}}
	h.World(world)
	_, err := h.Pilot(t.Context(), "request pushback")
	require.NoError(t, err)
	pushed := groundState(t, h).Pushback
	require.NotNil(t, pushed)
	require.True(t, pushed.Approved)
	before := map[string]time.Time{}
	held, err := zones.Held(t.Context(), "PUSH", "1")
	require.NoError(t, err)
	require.NotEmpty(t, held)
	for _, zone := range held {
		before[zone.Place] = zone.Until
	}

	h.Advance(6 * time.Minute)
	_, err = h.World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	held, err = zones.Held(t.Context(), "PUSH", "1")
	require.NoError(t, err)
	require.Len(t, held, len(before))
	for _, zone := range held {
		assert.True(t, zone.Until.After(before[zone.Place].Add(5*time.Minute)), "%s is held for longer", zone.Place)
	}
}
