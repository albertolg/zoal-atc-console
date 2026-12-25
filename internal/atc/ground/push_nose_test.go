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

// longLane is the test field with three more junctions on Alpha between A1
// and A2, so two pushes into it need share no junction, and optionally a longer way
// to runway 14 by the south-west.
func longLane(west bool) contract.Surface {
	field := faaComplex()
	between := func(id string, part float64) contract.SurfaceNode {
		a, b := places["a1"], places["a2"]
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, Name: "A",
			LatitudeDeg: a[0] + part*(b[0]-a[0]), LongitudeDeg: a[1] + part*(b[1]-a[1])}
	}
	field.Nodes = append(field.Nodes, between("M1", 0.2), between("M2", 0.4), between("M3", 0.6))
	var edges []contract.SurfaceEdge
	for _, edge := range field.Edges {
		if edge.From != "FAA_COMPLEX_A1" || edge.To != "FAA_COMPLEX_A2" {
			edges = append(edges, edge)
		}
	}
	field.Edges = append(edges,
		contract.SurfaceEdge{From: "FAA_COMPLEX_A1", To: "M1", Taxiway: "A"},
		contract.SurfaceEdge{From: "M1", To: "M2", Taxiway: "A"},
		contract.SurfaceEdge{From: "M2", To: "M3", Taxiway: "A"},
		contract.SurfaceEdge{From: "M3", To: "FAA_COMPLEX_A2", Taxiway: "A"})
	if west {
		field.Nodes = append(field.Nodes, contract.SurfaceNode{ID: "W1", Kind: contract.SurfaceTaxiway, Name: "W",
			LatitudeDeg: 38.995, LongitudeDeg: -104.007})
		field.Edges = append(field.Edges,
			contract.SurfaceEdge{From: "FAA_COMPLEX_A1", To: "W1", Taxiway: "W"},
			contract.SurfaceEdge{From: "W1", To: "FAA_COMPLEX_H14", Taxiway: "W"})
	}
	return field
}

// facingPushed is an aircraft at Gate 12 asking to push while another stands at
// M3 at the end of its push, its nose down Alpha toward A1.
func facingPushed(t *testing.T, west bool) (*scenario.Harness, *authority) {
	t.Helper()
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("FAA-COMPLEX", "facing", "pushback", scenarioNow.Add(time.Hour),
		[]string{"FAA_COMPLEX_A2", "M3", "M2"}) {
		zones.give(zone)
	}
	h := groundGiven(t, ground.Dependencies{
		Model: judging("pushback_request", 0.95, nil), Stations: stations(), Zones: zones, Field: working("14"),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return longLane(west), true, nil
		}),
	})
	world := atGate()
	other := target("facing", "a2", scenarioNow)
	other.FlightID, other.Callsign, other.AircraftType = "facing", "DAL1704", "B739"
	other.Identification = contract.IdentificationReported
	m3 := longLane(west).Nodes[len(faaComplex().Nodes)+2]
	other.LatitudeDeg, other.LongitudeDeg = m3.LatitudeDeg, m3.LongitudeDeg
	world.Tracks = []contract.Track{other}
	h.World(world)
	return h, zones
}

// At a simulated Atlanta, EDV4644 was pushed to face an aircraft already pushed
// into the same lane, and each waited for the other for half an hour.
func TestAPushFacesAwayFromAnAircraftAlreadyPushedIntoTheLane(t *testing.T) {
	h, _ := facingPushed(t, true)
	pushed, err := h.Pilot(context.Background(), "Ground, Test one two three, request pushback")
	require.NoError(t, err)
	push := pushbackElement(t, pushed.Transmission)
	at, west := push.Route[len(push.Route)-1], contract.SurfaceNode{LatitudeDeg: 38.995, LongitudeDeg: -104.007}
	assert.InDelta(t, at.BearingTo(west.Position()), *push.FacingDeg, 0.5, "the other way, not up Alpha into the other nose")
}

// With one way out, the push waits until the aircraft facing it has gone.
func TestAPushWithOneWayOutWaitsForTheAircraftFacingIt(t *testing.T) {
	ctx := context.Background()
	h, zones := facingPushed(t, false)
	held, err := h.Pilot(ctx, "Ground, Test one two three, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback")

	require.NoError(t, zones.Release(ctx, "FAA-COMPLEX", "facing"))
	h.World(atGate())
	cleared, err := h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	pushbackElement(t, cleared.Transmission)
}
