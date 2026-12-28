package scenario_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// At a simulated Denver SWA1471's way to the end of 35L went over 35L on Echo Alpha.
// Tower had it as ready to depart there, and it crossed with no clearance to. It is
// cleared across, goes back to Ground for the rest of its taxi, and comes to Tower again
// at the end of the runway, with nothing left over from the crossing.
func TestADepartureAcrossItsOwnRunwayIsClearedOverAndThenForTakeOff(t *testing.T) {
	body, err := os.ReadFile("../../internal/atc/ground/testdata/kden_surface.json")
	require.NoError(t, err)
	var denver contract.Surface
	require.NoError(t, json.Unmarshal(body, &denver))
	surfaces := contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return denver, true, nil })
	runways := scenario.NewRunways()
	gnd, err := scenario.New(ground.New(ground.Dependencies{Surfaces: surfaces, Model: &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 35L"}},
	}}}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel}).Tune(groundChannel)
	twr, err := scenario.New(tower.New(tower.Dependencies{Surfaces: surfaces, Runways: runways, Model: &sequence{turns: []judgement{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "35L"}},
	}}}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "KDEN_TWR", Facility: "KDEN", FrequencyHz: towerChannel}).Tune(towerChannel)

	place := func(latitude, longitude, heading, knots float64) contract.WorldView {
		return contract.WorldView{Ownship: contract.AircraftState{
			LatitudeDeg: latitude, LongitudeDeg: longitude, HeadingDeg: heading, GroundspeedKts: knots, OnGround: true,
		}}
	}
	reports := func(h *scenario.Harness, world contract.WorldView) atcruntime.Result {
		t.Helper()
		result, err := h.Advance(30*time.Second).World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return result
	}
	passes := func(to *scenario.Harness, from atcruntime.Result, kind string) atcruntime.Result {
		t.Helper()
		sent := effect(t, from.Coordination, kind)
		result, err := to.Coordination(t.Context(), contract.CoordinationEvent{Kind: sent.Kind, From: sent.From, To: sent.To, Payload: sent.Payload})
		require.NoError(t, err)
		return result
	}
	// called is Ground offering the aircraft where it stands, and what Tower says to its call.
	called := func(world contract.WorldView) string {
		t.Helper()
		sent := passes(gnd, passes(twr, reports(gnd, world), "ground.handoff"), "tower.handoff_accepted")
		require.NotNil(t, sent.Transmission, "sent to Tower")
		said, err := twr.World(world).Pilot(t.Context(), "tower, test one two three")
		require.NoError(t, err)
		require.NotNil(t, said.Transmission)
		return said.Transmission.Text
	}

	_, err = gnd.World(place(39.834667, -104.662622, 1, 0)).Pilot(t.Context(), "taxi to runway three five left")
	require.NoError(t, err)
	require.NoError(t, gnd.Played(t.Context()))
	menu, _, err := gnd.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, menu.Items[0].Readback)
	_, err = gnd.Press(t.Context(), menu.Items[0].Key)
	require.NoError(t, err)

	assert.Equal(t, "TEST123, cross runway three five left.", called(place(39.832252, -104.659249, 270, 0)))
	reports(twr, place(39.83226, -104.6606, 270, 15))
	across := reports(twr, place(39.83227, -104.66243, 270, 15))
	_, held := runways.Held("KDEN", "17R/35L")
	assert.False(t, held, "the runway is given back")
	resumed := passes(gnd, across, "tower.handoff")
	require.NotNil(t, resumed.Transmission)
	assert.Contains(t, resumed.Transmission.Text, "hold short of runway three five left")

	assert.Empty(t, reports(gnd, place(39.83227, -104.66243, 180, 0)).Coordination, "not offered on the way")
	assert.Contains(t, called(place(39.82932, -104.66195, 90, 0)), "runway three five left, cleared for takeoff")
}
