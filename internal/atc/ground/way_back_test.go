package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// towerAsks is Tower's message about the way beyond 14.
func towerAsks(kind, id string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": "14", "requestId": id})
	return contract.CoordinationEvent{Kind: kind, From: contract.RoleTower, To: contract.RoleGround, Payload: payload, FromStation: "TOWER"}
}

// awayAtTheLine is crossingAlpha lent to Tower and stopped at the line for 14.
func awayAtTheLine(t *testing.T, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	h := crossingAlpha(t, zones)
	require.Equal(t, "14", report(t, h, at("hold14")))
	_, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	return h
}

// pushedPast asks for a push from a stand on Alpha past 14, for a departure from one
// runway, and answers whether it was approved.
func pushedPast(t *testing.T, zones *authority, runway string) bool {
	t.Helper()
	field := faaComplex()
	stand := contract.SurfaceNode{ID: "FAR", Kind: contract.SurfaceParking, Name: "Gate 40", LatitudeDeg: 39.0070, LongitudeDeg: -103.9858}
	field.Nodes = append(field.Nodes, stand)
	field.Edges = append(field.Edges, contract.SurfaceEdge{From: "FAR", To: "FAA_COMPLEX_A3", Taxiway: ""})
	h := groundGiven(t, ground.Dependencies{
		Model: judging("pushback_request", 0.95, nil), Stations: stations(), Zones: zones, Field: working(runway),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return field, true, nil }),
	})
	h.Flight(contract.FlightView{ID: "pushing", Callsign: "PUSHING"}).Tune(groundChannel)
	world := standingAt(stand.LatitudeDeg, stand.LongitudeDeg)
	world.Ownship.HeadingDeg = 143
	answered, err := h.World(world).Pilot(t.Context(), "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, answered.Transmission)
	for _, place := range zones.places("pushing") {
		assert.NotContains(t, place, "crossing", "marks are asked for and not kept")
	}
	return len(zones.places("pushing")) > 0
}

// AAL570 stood 26 minutes at its gate for pavement beyond a runway that aircraft
// waiting to cross had reserved (#1693).
func TestAPushIsApprovedOntoAWayBeyondGivenBack(t *testing.T) {
	zones := newAuthority()
	waiting := awayAtTheLine(t, zones)
	require.False(t, pushedPast(t, zones, "25"), "while it is held")
	_, err := waiting.Coordination(t.Context(), towerAsks("tower.way_beyond_returned", ""))
	require.NoError(t, err)
	assert.True(t, pushedPast(t, zones, "25"))
}

// One whose way out is over that same crossing would face the aircraft at the line, and
// neither could go.
func TestAPushThatWouldFaceTheAircraftWaitingToCrossIsHeld(t *testing.T) {
	zones := newAuthority()
	waiting := awayAtTheLine(t, zones)
	_, err := waiting.Coordination(t.Context(), towerAsks("tower.way_beyond_returned", ""))
	require.NoError(t, err)
	assert.False(t, pushedPast(t, zones, "07"))
}

// Asked for again and not free, it is kept from newcomers until the aircraft has it.
func TestNobodyIsPushedOntoAWayBeyondThatIsWantedAgain(t *testing.T) {
	zones := newAuthority()
	waiting := awayAtTheLine(t, zones)
	_, err := waiting.Coordination(t.Context(), towerAsks("tower.way_beyond_returned", ""))
	require.NoError(t, err)
	zones.give(taxiZone("coming", "FAA_COMPLEX_H25", "FAA_COMPLEX_A4"))
	zones.give(taxiZone("coming", "FAA_COMPLEX_A4", "FAA_COMPLEX_A3"))
	asked, err := waiting.Coordination(t.Context(), towerAsks("tower.way_beyond_wanted", "one"))
	require.NoError(t, err)
	require.Empty(t, asked.Coordination, "not free")
	require.NoError(t, zones.Release(t.Context(), "FAA-COMPLEX", "coming"))
	assert.False(t, pushedPast(t, zones, "25"), "it has its turn first")

	answered, err := waiting.Coordination(t.Context(), towerAsks("tower.way_beyond_wanted", "one"))
	require.NoError(t, err)
	require.Len(t, answered.Coordination, 1)
	assert.Equal(t, "TOWER", answered.Coordination[0].StationID)
	assert.Contains(t, zones.places("flight-1"), "segment:FAA_COMPLEX_A3|FAA_COMPLEX_A4")
}
