package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// linesFor08R is where Miami's arrivals off 08L cross 08R, as the simulator's diagram
// has it: Mike to the south, Mike niner up to the hold line, Lima niner beyond it.
func linesFor08R() contract.Surface {
	node := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		kind := contract.SurfaceTaxiway
		if runway != "" {
			kind = contract.SurfaceRunwayHold
		}
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	return contract.Surface{AirportID: "KMIA", Name: "Miami Intl", Runways: []contract.Runway{
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "8R", LatitudeDeg: 25.8007005, LongitudeDeg: -80.3014304}, {Ident: "26L", LatitudeDeg: 25.8020175, LongitudeDeg: -80.2695354}}},
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "8L", LatitudeDeg: 25.8029, LongitudeDeg: -80.3014}, {Ident: "26R", LatitudeDeg: 25.8042, LongitudeDeg: -80.2696}}},
	}, Nodes: []contract.SurfaceNode{
		node("n168", "", 25.800414, -80.281876), node("n170", "", 25.800517, -80.279368), node("n116", "26L", 25.800796, -80.279375),
		node("n366", "", 25.800978, -80.279532), node("n364", "", 25.801602, -80.279611), node("n44", "26L", 25.80238, -80.279656),
		node("n267", "", 25.802702, -80.279706),
	}, Edges: []contract.SurfaceEdge{
		{From: "n168", To: "n170", Taxiway: "M"}, {From: "n170", To: "n116", Taxiway: "M9"}, {From: "n116", To: "n366", Taxiway: "M9"},
		{From: "n366", To: "n364", Taxiway: "M9"}, {From: "n364", To: "n44", Taxiway: "L9"}, {From: "n44", To: "n267", Taxiway: "L9"},
	}}
}

// The recorded positions at minute 77.1 of a simulated flight, when Tower said "cross".
var (
	n74vz   = facingAt(25.800655, -80.279361, 356) // At the hold line.
	eny3640 = facingAt(25.800496, -80.279871, 87)  // 54 metres behind it on Mike.
)

// turningOff is AAL2591 leaving 08L for Lima niner at 15 knots.
func turningOff(view contract.WorldView) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "participant:AAL2591", FlightID: "AAL2591", Callsign: "AAL2591", LatitudeDeg: 25.803657, LongitudeDeg: -80.281596,
		OnGround: true, Motion: contract.MotionMoving, GroundspeedKts: 15, GroundTrackDeg: 102,
	})
	return view
}

func crossing08R(t *testing.T, view contract.WorldView) (func(contract.WorldView) *contract.Transmission, string) {
	t.Helper()
	h := working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: judging("crossing_request", 0.95, map[string]string{"runway": "8R"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return linesFor08R(), true, nil
		}),
		Runways: newAuthority(), Stations: stations(),
	})
	_, err := h.Coordination(t.Context(), lentToCross("8R", "gate"))
	require.NoError(t, err)
	result := checksIn(t, h.World(view))
	require.NotNil(t, result.Transmission)
	return func(view contract.WorldView) *contract.Transmission {
		h.World(view)
		return reportAfter(t, h, time.Minute).Transmission
	}, result.Transmission.Text
}

// ENY3640 was cleared across 08R with N74VZ standing at the line in front of it.
func TestACrossingWaitsForOneStoppedAtTheHoldLine(t *testing.T) {
	later, said := crossing08R(t, seenFrom(eny3640, n74vz))
	assert.Equal(t, "TEST123, hold short of runway zero eight right.", said)
	next := later(seenFrom(eny3640))
	require.NotNil(t, next, "first in the line now, without calling again")
	assert.Contains(t, next.Text, "cross runway zero eight right")

	_, said = crossing08R(t, seenFrom(n74vz, eny3640))
	assert.Contains(t, said, "cross runway zero eight right", "the one at the line is not behind the other")
}

// At that moment AAL2591 was turning off 08L onto the taxiway the crossing ends on.
func TestACrossingWaitsForAnArrivalTurningOffTowardIt(t *testing.T) {
	later, said := crossing08R(t, turningOff(seenFrom(n74vz)))
	assert.Equal(t, "TEST123, hold short of runway zero eight right, traffic on the far side.", said)
	next := later(seenFrom(n74vz))
	require.NotNil(t, next)
	assert.Contains(t, next.Text, "cross runway zero eight right")

	rollingOut := turningOff(seenFrom(n74vz))
	rollingOut.Tracks[len(rollingOut.Tracks)-1].GroundspeedKts = 90
	_, said = crossing08R(t, rollingOut)
	assert.Contains(t, said, "cross runway zero eight right", "one rolling out goes on past")
}
