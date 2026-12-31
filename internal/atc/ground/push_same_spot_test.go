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

// At a simulated O'Hare H9 and K10 push onto one point, and SKW3841 and ACA500
// were approved two seconds apart. Both stood on it, each told to hold for the
// other.
func TestTwoStandsAreNotPushedOntoOneSpot(t *testing.T) {
	ctx := context.Background()
	zones := newAuthority()
	// Gate C is beside Gate A, and its lead-in ends on the same junction.
	gateC := contract.SurfaceNode{ID: "P_gatec", Kind: contract.SurfaceParking, Name: "Gate C",
		LatitudeDeg: 45.0010, LongitudeDeg: -74.9994}
	at := func(flightID string, stand contract.WorldView) *scenario.Harness {
		h, err := scenario.New(ground.New(ground.Dependencies{
			Model: judging("pushback_request", 0.95, nil), Stations: stations(), Zones: zones,
			Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
				field := pushField()
				field.Nodes = append(field.Nodes, gateC)
				field.Edges = append(field.Edges, contract.SurfaceEdge{From: "P_gatec", To: "P_a"})
				return field, true, nil
			}),
		}))
		require.NoError(t, err)
		h.Flight(contract.FlightView{ID: flightID, Callsign: "TEST" + flightID})
		h.Station(contract.StationView{ID: "PUSH_GND", Facility: "PUSH", FrequencyHz: groundChannel})
		h.Tune(groundChannel)
		h.World(stand)
		return h
	}
	first := at("skw3841", parkedAt("gatea"))
	pushed, err := first.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, pushed.Transmission)
	require.Contains(t, pushed.Transmission.Text, "push back approved, tail east")

	second := at("aca500", contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: gateC.LatitudeDeg, LongitudeDeg: gateC.LongitudeDeg, OnGround: true}})
	held, err := second.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback")
	assert.NotEmpty(t, zones.placesAt("PUSH", "skw3841"))
	assert.Empty(t, zones.placesAt("PUSH", "aca500"), "a held push takes no pavement")

	// The first aircraft taxis, and its push's pavement is released.
	require.NoError(t, zones.Release(ctx, "PUSH", "skw3841"))
	approved, err := second.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved, tail east", "the same way out, so only the spot was in question")
}

// At a simulated Denver SWA2251 was pushed off gate A60 and stood there for its taxi. UAL1029 took
// the gate and was approved the same push half an hour later, onto SWA2251: neither moved again.
func TestTheNextPushOffAStandWaitsForTheLastOne(t *testing.T) {
	ctx, zones, intent := t.Context(), newAuthority(), "pushback_request"
	southwest := denverDeparture(t, zones, "SWA2251", &intent)
	southwest.World(standing(39.853327, -104.668942, 359.4))
	pushed, err := southwest.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, pushed.Transmission)
	require.Contains(t, pushed.Transmission.Text, "push back approved, tail west")

	united := denverDeparture(t, zones, "UAL1029", &intent)
	united.World(standing(39.853327, -104.668942, 359.4, stopped("SWA2251", 39.853408, -104.667746, scenarioNow)))
	held, err := united.Pilot(ctx, "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback")
	assert.Empty(t, zones.placesAt("KDEN", "UAL1029"), "a held push takes no pavement")

	// SWA2251 has taxied away.
	require.NoError(t, zones.Release(ctx, "KDEN", "SWA2251"))
	approved, err := united.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved, tail west")
}
