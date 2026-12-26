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

// The last gate of a row, where the taxi line ends:
//
//	Gate
//	 |
//	 C ------ D ------ E
//
// The push ends at C, swung so the tail points the way the line does not go,
// and the aircraft taxis off toward D without turning round.
func TestAPushWhereTheTaxiLineEndsIsSwungOntoTheEndOfIt(t *testing.T) {
	node := func(id string, kind contract.SurfaceNodeKind, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, Name: id, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	field := contract.Surface{AirportID: "PUSH", Name: "End of line", Nodes: []contract.SurfaceNode{
		node("gate", contract.SurfaceParking, 45.0006, -75.0000),
		node("c", contract.SurfaceTaxiway, 45.0000, -75.0000),
		node("d", contract.SurfaceTaxiway, 45.0000, -74.9993),
		node("e", contract.SurfaceTaxiway, 45.0000, -74.9986),
	}, Edges: []contract.SurfaceEdge{
		{From: "gate", To: "c"}, {From: "c", To: "d", Taxiway: "A"}, {From: "d", To: "e", Taxiway: "A"},
	}}
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("pushback_request", 0.95, nil), Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: "1", Callsign: "TEST1"})
	h.Station(contract.StationView{ID: "PUSH_GND", Facility: "PUSH", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.World(contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 45.0006, LongitudeDeg: -75, OnGround: true}})

	answer, err := h.Pilot(context.Background(), "request pushback")
	require.NoError(t, err)
	require.NotNil(t, answer.Transmission)
	push := pushbackElement(t, answer.Transmission)
	require.NotNil(t, push.FacingDeg)
	assert.InDelta(t, 90, *push.FacingDeg, 1, "nose toward D, tail past the end of the line")
	require.Len(t, push.Route, 2, "pushed to C and no further")
	assert.InDelta(t, -75.0000, push.Route[1].LongitudeDeg, 1e-6)
}
