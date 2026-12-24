package center_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// onAVector is the aircraft at 74 west checking in on a heading somebody else
// gave it, with the route the eastbound fixes draw.
func onAVector(t *testing.T, world contract.WorldView, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000", "heading": "270"},
	}}, next...)}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
			DestinationICAO: "LOWW", Route: "DCT WESTO DCT ANTEG DCT EASTB UN491 EASTC",
			AltitudeFt: 35000, CruiseAltitudeFt: 35000, ClearanceID: "cx-1", IssuedBy: "CYUL_DEL",
		}},
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := eastboundFixes[ident]
			return fix, found, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), "montreal center, with you, flying heading 270 to avoid traffic, flight level 350")
	require.NoError(t, err)
	require.NotNil(t, centerState(t, h).OnVector)
	return h
}

// onTheVector is the aircraft at 74 west on the vector, heading away from ANTEG.
func onTheVector(traffic ...contract.Track) contract.WorldView {
	world := flying(-74, 35000, 270)
	world.Tracks = traffic
	return world
}

// Out of Toronto AC21 checked in on Departure's vector and was never turned
// back (C54). With the turn clear, the next fix on the route.
func TestAnAircraftCheckingInOnAVectorIsTurnedBackToItsRoute(t *testing.T) {
	h := onAVector(t, onTheVector())

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct ANTEG.", result.Transmission.Text)
	assert.Nil(t, centerState(t, h).OnVector, "the vector is over")
}

// traffic is an aircraft at the same level coming west along the direct
// track, between the aircraft and ANTEG.
func traffic() contract.Track {
	return contract.Track{
		ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "B772",
		LatitudeDeg: 45.5, LongitudeDeg: -73.6, AltitudeFtMSL: 35000,
		GroundTrackDeg: 270, GroundspeedKts: 480, Motion: contract.MotionMoving,
	}
}

// Not into traffic: the vector stands until the turn is clear, and a pilot
// asking is told why.
func TestTheTurnBackWaitsForTraffic(t *testing.T) {
	h := onAVector(t, onTheVector(traffic()),
		judgementStub{Intent: "direct_request", Confidence: 0.92, Slots: map[string]string{}})

	quiet, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if quiet.Transmission != nil {
		assert.NotContains(t, quiet.Transmission.Text, "direct")
	}
	require.NotNil(t, centerState(t, h).OnVector)

	asked, err := h.Pilot(context.Background(), "request resume own navigation")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, "TEST123, unable, traffic, continue heading two seven zero, expect direct ANTEG.", asked.Transmission.Text)
}

// A vector on the handoff is the same fact as one in the check-in.
func TestAVectorOnTheHandoffIsTaken(t *testing.T) {
	h, err := scenario.New(center.New(center.Dependencies{Model: judging("check_in", 0.95, nil), Airspace: airspace()}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "headingDeg": 270, "toward": "KEDSI"})
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter, Payload: payload,
	})
	require.NoError(t, err)
	vector := centerState(t, h).OnVector
	require.NotNil(t, vector)
	assert.Equal(t, 270, vector.HeadingDeg)
	assert.Equal(t, "KEDSI", vector.Toward)
}
