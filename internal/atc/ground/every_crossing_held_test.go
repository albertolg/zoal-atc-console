package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareThereAndBack is the way UAL2771 was sent to its hangar at a simulated
// O'Hare: over 27L on Foxtrot Foxtrot, round on Echo, back over 27L, and then over
// 27C. The places, names and identifiers are the global scenery's, less the stand
// and the taxiways not used.
func ohareThereAndBack() contract.Surface {
	node := func(id string, kind contract.SurfaceNodeKind, runway string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: kind, Runway: runway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	stand := node("s323", contract.SurfaceParking, "", 41.9905, -87.930168)
	stand.Name = "Gate 1"
	return contract.Surface{
		AirportID: "KORD",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "9C", LatitudeDeg: 41.9883034, LongitudeDeg: -87.9315687},
				{Ident: "27C", LatitudeDeg: 41.9883095, LongitudeDeg: -87.8902418},
			}, WidthFt: 200},
			{Ends: []contract.RunwayEnd{
				{Ident: "9R", LatitudeDeg: 41.98389, LongitudeDeg: -87.9293},
				{Ident: "27L", LatitudeDeg: 41.983894, LongitudeDeg: -87.8891},
			}, WidthFt: 150},
		},
		Nodes: []contract.SurfaceNode{
			node("n485", contract.SurfaceTaxiway, "", 41.986791, -87.924086),
			node("n412", contract.SurfaceRunwayHold, "27L", 41.984716, -87.924082),
			node("n415", contract.SurfaceTaxiway, "", 41.983891, -87.924081),
			node("n425", contract.SurfaceRunwayHold, "27L", 41.983097, -87.924079),
			node("n428", contract.SurfaceTaxiway, "", 41.982797, -87.924072),
			node("n439", contract.SurfaceTaxiway, "", 41.982796, -87.926474),
			node("n556", contract.SurfaceRunwayHold, "27L", 41.983063, -87.926478),
			node("n414", contract.SurfaceTaxiway, "", 41.98389, -87.92648),
			node("n413", contract.SurfaceRunwayHold, "27L", 41.984715, -87.92648),
			node("n484", contract.SurfaceTaxiway, "", 41.98679, -87.926486),
			node("n483", contract.SurfaceTaxiway, "", 41.986791, -87.930167),
			node("n420", contract.SurfaceRunwayHold, "27C", 41.987473, -87.930166),
			node("n751", contract.SurfaceTaxiway, "", 41.988304, -87.930167),
			node("n419", contract.SurfaceRunwayHold, "27C", 41.989123, -87.930168),
			stand,
		},
		Edges: []contract.SurfaceEdge{
			{From: "n485", To: "n412", Taxiway: "FF"}, {From: "n412", To: "n415", Taxiway: "FF"},
			{From: "n415", To: "n425", Taxiway: "FF"}, {From: "n425", To: "n428", Taxiway: "FF"},
			{From: "n428", To: "n439", Taxiway: "G"}, {From: "n439", To: "n556", Taxiway: "SS"},
			{From: "n556", To: "n414", Taxiway: "SS"}, {From: "n414", To: "n413", Taxiway: "SS"},
			{From: "n413", To: "n484", Taxiway: "SS"}, {From: "n484", To: "n483", Taxiway: "E"},
			{From: "n483", To: "n420", Taxiway: "VV"}, {From: "n420", To: "n751", Taxiway: "VV"},
			{From: "n751", To: "n419", Taxiway: "VV"}, {From: "n419", To: "s323"},
		},
	}
}

const towerChannelORD contract.FrequencyHz = 132_700_000

// sentThereAndBack is Ground with an aircraft that has been given that route.
func sentThereAndBack(t *testing.T) (*scenario.Harness, *ground.TaxiInstruction) {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: saying(
			judgementStub{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "Gate 1"}},
			judgementStub{Intent: "contact", Confidence: 0.95, Slots: map[string]string{}},
		),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return ohareThereAndBack(), true, nil
		}),
		Zones: newAuthority(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	return h, issuedTaxi(t, h.Tune(groundChannel), standingAt(41.986791, -87.924086))
}

// readItBack is the pilot pressing the readback of what Ground last said.
func readItBack(t *testing.T, h *scenario.Harness) {
	t.Helper()
	require.NoError(t, h.Played(t.Context()))
	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, menu.Items[0].Readback)
	_, err = h.Press(t.Context(), menu.Items[0].Key)
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.ReadBack)
}

// takenAcross is Tower taking the aircraft at a line, putting it over the runway
// and giving it back.
func takenAcross(t *testing.T, h *scenario.Harness, runway string, beyond contract.WorldView) {
	t.Helper()
	_, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", runway))
	require.NoError(t, err)
	h.Tune(towerChannelORD).World(beyond)
	_, err = h.Coordination(t.Context(), *towerSays("tower.handoff", runway))
	require.NoError(t, err)
}

// At a simulated O'Hare UAL2771 and RPA3690 were told to hold short of 27L, cleared
// across it once, and went back over it on the next taxiway without a clearance.
// UAL2771 was told about 27C when it was at the line. It went over that too, and
// UAL529 went around. Neither stops after a crossing, so each hold short has to be
// known before the first one.
func TestEveryRunwayOnARouteIsHeldShortOfAndSaidWithTheRoute(t *testing.T) {
	_, taxi := sentThereAndBack(t)
	assert.Equal(t, []string{"n485", "n412", "n415", "n425", "n428", "n439", "n556", "n414", "n413", "n484", "n483",
		"n420", "n751", "n419", "s323"}, taxi.Path)
	assert.Equal(t, ground.HoldPoint{Runway: "27L", Line: "n412"}, ground.HoldPoint{Runway: taxi.HoldShort, Line: taxi.HoldLine})
	assert.Equal(t, []ground.HoldPoint{{Runway: "27L", Line: "n556"}, {Runway: "27C", Line: "n420"}}, taxi.Later)
	assert.Contains(t, taxi.Text, ", hold short of runway two seven left, hold short of runway two seven left again, "+
		"hold short of runway two seven center.")
	assert.Equal(t, []string{"27L", "27L", "27C"}, taxi.Taxi.HoldShort)
}

func TestEveryCrossingIsOfferedToTowerAtItsOwnLine(t *testing.T) {
	h, _ := sentThereAndBack(t)
	readItBack(t, h)
	require.Equal(t, "27L", report(t, h, standingAt(41.98479, -87.924082)))
	takenAcross(t, h, "27L", standingAt(41.98290, -87.924076))

	taxi := groundState(t, h).Taxi
	require.Equal(t, "n556", taxi.HoldLine, "held short of it again before anybody has said anything more")
	assert.Equal(t, "27L", taxi.HoldShort)
	assert.Equal(t, geo.At(41.983097, -87.924079), taxi.Taxi.Route[0], "the rest of the way, from the far side")

	h.Tune(groundChannel)
	assert.Empty(t, report(t, h, standingAt(41.98280, -87.924072)), "not at the line it has just come over")
	require.Equal(t, "27L", report(t, h, standingAt(41.98300, -87.926478)))
	takenAcross(t, h, "27L", standingAt(41.98490, -87.92648))
	require.Equal(t, "n420", groundState(t, h).Taxi.HoldLine)

	h.Tune(groundChannel)
	assert.Equal(t, "27C", report(t, h, standingAt(41.98740, -87.930166)))
	takenAcross(t, h, "27C", standingAt(41.98930, -87.930168))
	assert.Empty(t, groundState(t, h).Taxi.HoldShort)
}

// Until the hold shorts have been read back the aircraft stays at the first line,
// and it is asked for them again however long it stands there.
func TestAnAircraftIsNotOfferedForTheFirstCrossingUntilItHasReadBackTheRest(t *testing.T) {
	h, _ := sentThereAndBack(t)
	atTheLine := standingAt(41.98479, -87.924082)
	assert.Empty(t, report(t, h, atTheLine))
	for range 5 {
		h.Advance(3 * time.Minute)
		said, err := h.World(atTheLine).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NotNil(t, said.Transmission)
		assert.Contains(t, said.Transmission.Text, "hold short of runway two seven left again")
		require.NoError(t, h.Played(t.Context()))
		assert.Empty(t, groundState(t, h).OfferedToTower)
	}
	assert.NotZero(t, groundState(t, h).Taxi.AskedAt)
	readItBack(t, h)
	assert.Zero(t, groundState(t, h).Taxi.AskedAt, "asked no more")
	assert.Equal(t, "27L", report(t, h, atTheLine))
}

// An aircraft coming off the runway it holds short of next is not going onto it.
// One that has turned back to it is stopped as any other.
func TestAnAircraftComingOffTheRunwayIsNotToldToHoldShortOfIt(t *testing.T) {
	h, _ := sentThereAndBack(t)
	readItBack(t, h)
	require.Equal(t, "27L", report(t, h, standingAt(41.98479, -87.924082)))
	takenAcross(t, h, "27L", standingAt(41.98345, -87.92408))
	h.Tune(groundChannel)

	rolling := standingAt(41.98345, -87.92408)
	rolling.Ownship.HeadingDeg, rolling.Ownship.GroundspeedKts = 180, 12
	report(t, h, rolling)
	assert.Empty(t, groundState(t, h).AlertedRunway)

	rolling = standingAt(41.98345, -87.92648)
	rolling.Ownship.GroundspeedKts = 12
	report(t, h, rolling)
	assert.Equal(t, "27L", groundState(t, h).AlertedRunway)
}

// Lent to Tower at the line before its "continue taxi" was said, an aircraft came
// back still on record as held for traffic it had left on the other side of the
// runway, and was told to continue once more.
func TestAHoldForTrafficEndsWhenTowerHasTakenTheAircraftAcross(t *testing.T) {
	h, _ := sentThereAndBack(t)
	readItBack(t, h)
	rolling := standingAt(41.98560, -87.924084)
	rolling.Ownship.HeadingDeg, rolling.Ownship.GroundspeedKts = 180, 12
	rolling.Tracks = []contract.Track{{
		ID: "participant:other", FlightID: "other", Callsign: "OTHER", AircraftType: "B738",
		Class: contract.TrackParticipant, Identification: contract.IdentificationReported,
		LatitudeDeg: 41.98520, LongitudeDeg: -87.924083, OnGround: true,
		ObservedAt: scenarioNow, Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise,
		Actor: contract.ActorAircraft, Motion: contract.MotionStopped,
	}}
	report(t, h, rolling)
	require.NotEmpty(t, groundState(t, h).SpacingHeld)

	require.Equal(t, "27L", report(t, h, standingAt(41.98479, -87.924082)), "the hold not said yet, and the way clear")
	takenAcross(t, h, "27L", standingAt(41.98290, -87.924076))
	assert.Empty(t, groundState(t, h).SpacingHeld)
	h.Tune(groundChannel).Advance(time.Minute)
	said, err := h.World(standingAt(41.98280, -87.924072)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, said.Transmission)
}
