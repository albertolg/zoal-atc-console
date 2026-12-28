package scenario_test

import (
	"context"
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

// southCargo is the way from Papa beside 28R at O'Hare round the end of 28C to a
// stand. The places, names and identifiers are the global scenery's, less the stand.
func southCargo() contract.Surface {
	node := func(id string, kind contract.SurfaceNodeKind, runway string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	stand := node("s245", contract.SurfaceParking, "", 41.9615, -87.8935)
	stand.Name = "SC15"
	surface := contract.Surface{AirportID: "KORD", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "10L", LatitudeDeg: 41.9689863, LongitudeDeg: -87.9315632}, {Ident: "28R", LatitudeDeg: 41.9690623, LongitudeDeg: -87.8837878}}},
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "10C", LatitudeDeg: 41.9656933, LongitudeDeg: -87.9315484}, {Ident: "28C", LatitudeDeg: 41.9657607, LongitudeDeg: -87.8918053}}},
	}, Nodes: []contract.SurfaceNode{
		node("n648", contract.SurfaceTaxiway, "", 41.96741, -87.894393), node("n649", contract.SurfaceRunwayHold, "28R", 41.967412, -87.891118),
		node("n650", contract.SurfaceRunwayHold, "28R", 41.967417, -87.887789), node("n651", contract.SurfaceTaxiway, "", 41.967421, -87.886267),
		node("n720", contract.SurfaceTaxiway, "", 41.967492, -87.885861), node("n719", contract.SurfaceTaxiway, "", 41.967114, -87.886146),
		node("n734", contract.SurfaceRunwayHold, "28C", 41.966757, -87.886481), node("n733", contract.SurfaceTaxiway, "", 41.966538, -87.886741),
		node("n732", contract.SurfaceRunwayHold, "28C", 41.964248, -87.889441), node("n731", contract.SurfaceTaxiway, "", 41.964098, -87.889619),
		node("n730", contract.SurfaceTaxiway, "", 41.962081, -87.891998), stand,
	}}
	for i := 1; i < len(surface.Nodes); i++ {
		taxiway := "P"
		if i > 4 {
			taxiway = "Y"
		}
		surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: surface.Nodes[i-1].ID, To: surface.Nodes[i].ID, Taxiway: taxiway})
	}
	return surface
}

// At O'Hare GJS4587 was cleared across 28R from Papa, which goes beside it and not over
// it, and stopped at the line for 28C. Tower kept it, and 28R with it, for 102 minutes.
// It goes back to Ground there, which offers it for 28C, and Tower clears it across.
func TestAnAircraftAtTheNextRunwayIsHandedBackAndClearedAcrossThat(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return southCargo(), true, nil })
	runways := scenario.NewRunways()
	gnd, err := scenario.New(ground.New(ground.Dependencies{Surfaces: surfaces, Model: &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "SC15"}},
	}}}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel}).Tune(groundChannel)
	contact := judgement{Intent: "contact", Confidence: 0.95}
	twr, err := scenario.New(tower.New(tower.Dependencies{Surfaces: surfaces, Runways: runways, Model: &sequence{turns: []judgement{contact, contact}}}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "KORD_TWR", Facility: "KORD", FrequencyHz: towerChannel}).Tune(towerChannel)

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
	// cleared is Ground offering the aircraft where it stands, and Tower clearing it.
	cleared := func(world contract.WorldView) string {
		t.Helper()
		offered := reports(gnd, world)
		passes(gnd, passes(twr, offered, "ground.handoff"), "tower.handoff_accepted")
		said, err := twr.World(world).Pilot(t.Context(), "tower, test one two three, holding short")
		require.NoError(t, err)
		require.NotNil(t, said.Transmission)
		return said.Transmission.Text
	}

	_, err = gnd.World(place(41.96741, -87.894393, 90, 0)).Pilot(t.Context(), "taxi to south cargo one five")
	require.NoError(t, err)
	require.NoError(t, gnd.Played(t.Context()))
	menu, _, err := gnd.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, menu.Items[0].Readback)
	_, err = gnd.Press(t.Context(), menu.Items[0].Key)
	require.NoError(t, err)

	assert.Equal(t, "TEST123, proceed past the runway two eight right hold line.", cleared(place(41.967412, -87.891182, 89.9, 0)))
	reports(twr, place(41.967417, -87.887789, 89.9, 15))
	_, held := runways.Held("KORD", "10L/28R")
	require.True(t, held)

	atYankee := place(41.966798, -87.886443, 214.8, 0)
	back := reports(twr, atYankee)
	_, held = runways.Held("KORD", "10L/28R")
	assert.False(t, held)
	resumed := passes(gnd, back, "tower.handoff")
	require.NotNil(t, resumed.Transmission)
	assert.Contains(t, resumed.Transmission.Text, "hold short of runway two eight center")
	assert.Equal(t, "TEST123, cross runway two eight center.", cleared(atYankee))

	across := reports(twr, place(41.964098, -87.889619, 215, 15))
	_, held = runways.Held("KORD", "10C/28C")
	assert.False(t, held)
	assert.Equal(t, contract.RoleGround, effect(t, across.Coordination, "tower.handoff").To)
}
