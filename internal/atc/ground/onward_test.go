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

// ohareNorthEast is the corner of O'Hare where departures for 22L from the main
// terminals come over the end of 28R on November and Victor six, and departures
// for 28R from Terminal 5 come down Victor the other way. The places, names and
// identifiers are the global scenery's.
func ohareNorthEast() contract.Surface {
	hold := func(id, runway string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceRunwayHold, Runway: runway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	taxi := func(id string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	return contract.Surface{
		AirportID: "KORD",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "10L", LatitudeDeg: 41.9689863, LongitudeDeg: -87.9315632},
				{Ident: "28R", LatitudeDeg: 41.9690623, LongitudeDeg: -87.8837878},
			}, WidthFt: 150},
			{Ends: []contract.RunwayEnd{
				{Ident: "4R", LatitudeDeg: 41.9533624, LongitudeDeg: -87.8994235},
				{Ident: "22L", LatitudeDeg: 41.9699153, LongitudeDeg: -87.8798039},
			}, WidthFt: 150},
		},
		Nodes: []contract.SurfaceNode{
			taxi("n700", 41.970217, -87.890666), taxi("n702", 41.970225, -87.889251), taxi("n706", 41.970229, -87.884441),
			hold("n708", "28R", 41.970349, -87.883338), taxi("n709", 41.970445, -87.882801),
			hold("n229", "28R", 41.970884, -87.882803), taxi("n228", 41.971706, -87.882816),
			hold("n230", "22L", 41.971709, -87.881806), taxi("n656", 41.971712, -87.881171),
			hold("n657", "22L", 41.97217, -87.881172), taxi("n689", 41.972603, -87.881178),
			taxi("n223", 41.972721, -87.880803), taxi("n224", 41.973117, -87.880344),
			taxi("n222", 41.973308, -87.880124), taxi("n221", 41.973587, -87.880047),
			taxi("j215", 41.9742255, -87.8802363),
		},
		Edges: []contract.SurfaceEdge{
			{From: "n700", To: "n702", Taxiway: "N"}, {From: "n702", To: "n706", Taxiway: "N"},
			{From: "n706", To: "n708", Taxiway: "N"}, {From: "n708", To: "n709", Taxiway: "N"},
			{From: "n709", To: "n229", Taxiway: "V6"}, {From: "n229", To: "n228", Taxiway: "V6"},
			{From: "n228", To: "n230", Taxiway: "V"}, {From: "n230", To: "n656", Taxiway: "V"},
			{From: "n656", To: "n657", Taxiway: "V7"}, {From: "n657", To: "n689", Taxiway: "V7"},
			{From: "n689", To: "n223"}, {From: "n223", To: "n224"}, {From: "n224", To: "n222"},
			{From: "n222", To: "n221"}, {From: "n221", To: "j215"},
		},
	}
}

// ohareGround is Ground at O'Hare with one aircraft asking for one runway.
func ohareGround(t *testing.T, zones contract.SurfaceZones, flightID, runway string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": "runway " + runway}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return ohareNorthEast(), true, nil
		}),
		Zones: zones,
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: flightID, Callsign: flightID})
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// standingAt is an aircraft stopped on the field.
func standingAt(latitudeDeg, longitudeDeg float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitudeDeg, LongitudeDeg: longitudeDeg, OnGround: true,
	}}
}

// report is one position report, and the runway the aircraft was offered to Tower
// for because of it.
func report(t *testing.T, h *scenario.Harness, world contract.WorldView) string {
	t.Helper()
	_, err := h.World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return groundState(t, h).OfferedToTower
}

// issuedTaxi asks for the taxi and checks that it was given.
func issuedTaxi(t *testing.T, h *scenario.Harness, world contract.WorldView) *ground.TaxiInstruction {
	t.Helper()
	_, err := h.World(world).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	taxi := groundState(t, h).Taxi
	require.NotNil(t, taxi, "given its taxi, not held")
	return taxi
}

// At a simulated O'Hare RPA4393 stood at Terminal 5 for 105 minutes waiting to
// taxi to 28R. SKW5434, stopped at the hold line for 28R on November on its way to
// 22L, had Victor six and Victor reserved past the runway, and there was always
// another behind it. These are the positions at minute 31.
func TestAnAircraftWaitingToCrossDoesNotHoldThePavementPastTheRunway(t *testing.T) {
	zones := newAuthority()
	skw := ohareGround(t, zones, "SKW5434", "22L")
	taxi := issuedTaxi(t, skw, standingAt(41.970217, -87.890666))
	require.Equal(t, "28R", taxi.HoldShort)
	assert.Equal(t, "n708", taxi.ReservedTo)

	held := zones.placesAt("KORD", "SKW5434")
	assert.Contains(t, held, "segment:n706|n708", "as far as the line")
	assert.NotContains(t, held, "segment:n228|n229", "and not past the runway")

	issuedTaxi(t, ohareGround(t, zones, "RPA4393", "28R"), standingAt(41.974378, -87.88028))
}

// The two are now each on the other's way, either side of the runways they cross.
// Whichever reaches its line first is given the pavement between, and the other is
// kept at its own line, with room to pass, until the first is off it.
func TestTwoAircraftAreNotSentHeadOnOverACrossing(t *testing.T) {
	zones := newAuthority()
	skw, rpa := ohareGround(t, zones, "SKW5434", "22L"), ohareGround(t, zones, "RPA4393", "28R")
	issuedTaxi(t, skw, standingAt(41.970217, -87.890666))
	require.Equal(t, "n657", issuedTaxi(t, rpa, standingAt(41.974378, -87.88028)).ReservedTo)

	require.Equal(t, "28R", report(t, skw, standingAt(41.970341, -87.883413)), "SKW5434 is offered for its crossing")
	assert.Contains(t, zones.placesAt("KORD", "SKW5434"), "segment:n228|n229", "with the pavement past it")

	atItsLine := standingAt(41.97217, -87.881172)
	assert.Empty(t, report(t, rpa, atItsLine), "the way on is SKW5434's")
	assert.NotContains(t, zones.placesAt("KORD", "RPA4393"), "segment:n228|n230")

	require.NoError(t, zones.Release(t.Context(), "KORD", "SKW5434"), "SKW5434 has gone")
	assert.Equal(t, "22L", report(t, rpa, atItsLine))
	assert.Contains(t, zones.placesAt("KORD", "RPA4393"), "segment:n228|n230")
}

// The same for a pilot who calls at the line: told to hold short, and not offered.
func TestAPilotAtTheLineIsToldToHoldShortWhileTheWayOnIsTaken(t *testing.T) {
	zones := newAuthority()
	h := groundGiven(t, ground.Dependencies{
		Surfaces: surfaces(), Stations: stations(), Zones: zones,
		Model: &speaking{turns: []judgementStub{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
			{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		}},
	})
	issuedTaxi(t, h, at("gate12"))
	coming := taxiZone("coming", "FAA_COMPLEX_A4", "FAA_COMPLEX_A3")
	zones.give(coming)

	told, err := h.World(at("hold14")).Pilot(t.Context(), "holding short of runway one four")
	require.NoError(t, err)
	require.NotNil(t, told.Transmission)
	assert.Contains(t, told.Transmission.Text, "hold short of runway one four")
	assert.Empty(t, groundState(t, h).OfferedToTower)

	require.NoError(t, zones.Release(t.Context(), "FAA-COMPLEX", "coming"))
	assert.Equal(t, "14", report(t, h, at("hold14")), "and offered once it is free")
}

// crossingAlpha is an aircraft with a taxi from Gate 12 to runway 25, over 14.
func crossingAlpha(t *testing.T, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	h := complexGroundHolding(t, taxiRequest(), zones)
	require.Equal(t, "FAA_COMPLEX_H14", issuedTaxi(t, h, at("gate12")).ReservedTo)
	return h
}

// A route is refused for what lies past its first crossing as well as before it. An
// aircraft sent up to the line to face one coming would leave neither a way on.
func TestARouteIsRefusedForAnAircraftComingPastTheCrossing(t *testing.T) {
	zones := newAuthority()
	zones.give(taxiZone("coming", "FAA_COMPLEX_A4", "FAA_COMPLEX_A3"))
	h := complexGroundHolding(t, taxiRequest(), zones)
	_, err := h.World(at("gate12")).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	assert.Nil(t, groundState(t, h).Taxi)
	assert.Empty(t, zones.places("flight-1"))
}

// Nobody is pushed onto the far side of a crossing somebody is waiting to make who would
// have to come back over it. This one departs from 07.
func TestNobodyIsPushedOntoThePavementPastACrossingToComeBackOverIt(t *testing.T) {
	zones := newAuthority()
	crossing := crossingAlpha(t, zones)

	// The same field with a stand on Alpha past 14.
	field := faaComplex()
	stand := contract.SurfaceNode{ID: "FAR", Kind: contract.SurfaceParking, Name: "Gate 40", LatitudeDeg: 39.0070, LongitudeDeg: -103.9858}
	field.Nodes = append(field.Nodes, stand)
	field.Edges = append(field.Edges, contract.SurfaceEdge{From: "FAR", To: "FAA_COMPLEX_A3", Taxiway: ""})
	pushing := groundGiven(t, ground.Dependencies{
		Model: judging("pushback_request", 0.95, nil), Stations: stations(), Zones: zones, Field: working("07"),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return field, true, nil }),
	})
	pushing.Flight(contract.FlightView{ID: "pushing", Callsign: "PUSHING"}).Tune(groundChannel)
	world := standingAt(stand.LatitudeDeg, stand.LongitudeDeg)
	world.Ownship.HeadingDeg = 143
	held, err := pushing.World(world).Pilot(t.Context(), "Ground, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback")

	_, err = crossing.SessionEnded(t.Context(), "left")
	require.NoError(t, err)
	assert.Empty(t, zones.places("flight-1"), "its marks go with it")
	pushing.Advance(time.Second)
	cleared, err := pushing.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	pushbackElement(t, cleared.Transmission)
	for _, place := range zones.places("pushing") {
		assert.NotContains(t, place, "past a crossing", "asked for and not kept")
	}
}

// An aircraft that went over the runway without Tower is on pavement it was not
// given. It is given it as soon as it is seen there.
func TestAnAircraftAcrossWithoutTowerIsGivenThePavementItIsOn(t *testing.T) {
	zones := newAuthority()
	h := crossingAlpha(t, zones)
	report(t, h, at("a3"))
	assert.Contains(t, zones.places("flight-1"), "segment:FAA_COMPLEX_A3|FAA_COMPLEX_A4")
	assert.Empty(t, groundState(t, h).Taxi.ReservedTo)
}

// Tower may keep an aircraft waiting to cross for longer than a reservation
// lasts. The way on stays its own, or somebody would be sent up to meet it.
func TestThePavementPastACrossingIsRenewedWhileTowerHasTheAircraft(t *testing.T) {
	ctx := t.Context()
	zones := newAuthority()
	h := crossingAlpha(t, zones)
	require.Equal(t, "14", report(t, h, at("hold14")))
	_, err := h.Coordination(ctx, *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotEmpty(t, groundState(t, h).AwayAtTower)

	h.Tune(towerChannel)
	h.Advance(10 * time.Minute)
	report(t, h, at("hold14"))
	held, err := zones.Held(ctx, "FAA-COMPLEX", "flight-1")
	require.NoError(t, err)
	seen := false
	for _, zone := range held {
		if zone.Place == "segment:FAA_COMPLEX_A3|FAA_COMPLEX_A4" {
			seen = true
			assert.True(t, zone.Until.After(scenarioNow.Add(20*time.Minute)), "from the renewal")
		}
	}
	assert.True(t, seen, "still its own")
}
