package scenario_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The exchange neither controller can be tested for on its own.
//
// A runway in the way of a taxi belongs to Tower, and so does the aeroplane
// while it crosses. Ground lends it out at the hold line, Tower clears it
// across on its own frequency in its own words, and hands it back with the
// taxi unfinished. This runs both production modules against each other and
// carries the coordination between them by hand.
//
// It replaces a round trip in which Ground asked, Tower answered Ground, and
// Ground spoke the clearance. That shape put one clearance in two controllers'
// hands, and a live aircraft sat at a hold line because the answer reached
// Ground on a coordination it could not transmit from.
func TestGroundLendsTheAircraftToTowerAndGetsItBackAcross(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		if airport != "CYOW" {
			return contract.Surface{}, false, nil
		}
		return cyow(), true, nil
	})
	runways := scenario.NewRunways()

	taxiing := &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"}},
	}}
	gnd, err := scenario.New(ground.New(ground.Dependencies{Model: taxiing, Surfaces: surfaces}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "CYOW_GND", Facility: "CYOW", FrequencyHz: groundChannel})
	gnd.Tune(groundChannel).World(at("gate12"))

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model:    &sequence{turns: []judgement{{Intent: "contact", Confidence: 0.95}}},
		Surfaces: surfaces, Runways: runways,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold14"))

	// Ground sends the aircraft towards 25, and the route crosses 14.
	taxi, err := gnd.Pilot(context.Background(), "gate twelve, taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)
	assert.Contains(t, taxi.Transmission.Text, "hold short of runway one four")

	// At the hold line, Ground offers the aircraft rather than asking about
	// the pavement, and says nothing until somebody agrees to take it.
	gnd.World(at("hold14"))
	held, err := gnd.Pilot(context.Background(), "holding short runway one four")
	require.NoError(t, err)
	assert.Nil(t, held.Transmission)
	offer := effect(t, held.Coordination, "ground.handoff")
	assert.Equal(t, contract.RoleTower, offer.To)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(offer.Payload, &payload))
	assert.Equal(t, "crossing", payload["purpose"])

	// Tower takes it, and still says nothing: the pilot is not here yet.
	accepted, err := twr.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, Payload: offer.Payload,
	})
	require.NoError(t, err)
	assert.Nil(t, accepted.Transmission)
	acceptance := effect(t, accepted.Coordination, "tower.handoff_accepted")

	// Now Ground sends them over.
	sent, err := gnd.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: acceptance.Kind, From: acceptance.From, To: acceptance.To, Payload: acceptance.Payload,
	})
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")

	// And Tower, which owns the pavement, is the one that clears them across.
	scenario.RequireCrossing(t, twr, runways)

	// Across: the runway comes back and so does the aircraft.
	twr.World(at("on1432"))
	_, err = twr.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	twr.World(at("hold25"))
	done, err := twr.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, stillHeld := runways.Held("CYOW", "14/32")
	assert.False(t, stillHeld)
	back := effect(t, done.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleGround, back.To)

	resumed, err := gnd.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: back.Kind, From: back.From, To: back.To, Payload: back.Payload,
	})
	require.NoError(t, err)
	require.NotNil(t, resumed.Transmission)
	assert.Contains(t, resumed.Transmission.Text, "continue taxi to runway two five")
}

// A runway Tower has already given to a departing aircraft is one it will not
// put anybody else across, and the aeroplane stays at the line.
func TestTowerHoldsShortOfARunwayItHasGivenAway(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	runways := scenario.NewRunways()
	runways.Give("departing-flight", "14/32", "departure")

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model:    &sequence{turns: []judgement{{Intent: "contact", Confidence: 0.95}}},
		Surfaces: surfaces, Runways: runways,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold14"))

	lent, _ := json.Marshal(map[string]string{
		"runway": "14", "callsign": "TEST123", "purpose": "crossing", "destination": "25",
	})
	_, err = twr.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower, Payload: lent,
	})
	require.NoError(t, err)

	refused, err := twr.Pilot(context.Background(), "tower, test one two three, holding short one four")
	require.NoError(t, err)
	require.NotNil(t, refused.Transmission)
	assert.Contains(t, refused.Transmission.Text, "hold short of runway one four")
	assert.NotContains(t, refused.Transmission.Text, "cross runway")

	standing, held := runways.Held("CYOW", "14/32")
	require.True(t, held)
	assert.Equal(t, "departing-flight", standing.FlightID, "somebody else still has it")
}

const (
	groundChannel contract.FrequencyHz = 121900000
	towerChannel  contract.FrequencyHz = 118800000
)

var places = map[string][2]float64{
	"gate12": {45.312667, -75.6762},
	"hold07": {45.312749, -75.679955},
	"a1":     {45.313566, -75.677047},
	"a2":     {45.316543, -75.670657},
	"hold14": {45.319032, -75.665317},
	"a3":     {45.320298, -75.662601},
	"a4":     {45.32374, -75.655216},
	"hold25": {45.327551, -75.648194},
	// On 14/32 itself, which is where a crossing actually happens. It matters
	// that hold14 above is 106 metres from that centreline: an aircraft
	// correctly holding short is inside the margin that means "on the runway",
	// so being near the pavement cannot be what ends a crossing. Being seen on
	// it first is.
	"on1432": {45.323050, -75.668050},
}

// Ottawa, cut down to the one route these scenarios taxi: a departure to 25
// that has to cross 14 on the way.
func cyow() contract.Surface {
	node := func(id string, kind contract.SurfaceNodeKind, name, runway, at string) contract.SurfaceNode {
		return contract.SurfaceNode{
			ID: id, Kind: kind, Name: name, Runway: runway,
			LatitudeDeg: places[at][0], LongitudeDeg: places[at][1],
		}
	}
	return contract.Surface{
		AirportID: "CYOW",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "07", LatitudeDeg: 45.3132, LongitudeDeg: -75.6813},
				{Ident: "25", LatitudeDeg: 45.3283, LongitudeDeg: -75.6489},
			}},
			{Ends: []contract.RunwayEnd{
				{Ident: "14", LatitudeDeg: 45.3306, LongitudeDeg: -75.6764},
				{Ident: "32", LatitudeDeg: 45.3155, LongitudeDeg: -75.6597},
			}},
		},
		Nodes: []contract.SurfaceNode{
			node("CYOW_GATE12", contract.SurfaceParking, "Gate 12", "", "gate12"),
			node("CYOW_H07", contract.SurfaceRunwayHold, "", "07", "hold07"),
			node("CYOW_A1", contract.SurfaceTaxiway, "A", "", "a1"),
			node("CYOW_A2", contract.SurfaceTaxiway, "A", "", "a2"),
			node("CYOW_H14", contract.SurfaceRunwayHold, "", "14", "hold14"),
			node("CYOW_A3", contract.SurfaceTaxiway, "A", "", "a3"),
			node("CYOW_A4", contract.SurfaceTaxiway, "A", "", "a4"),
			node("CYOW_H25", contract.SurfaceRunwayHold, "", "25", "hold25"),
		},
		Edges: []contract.SurfaceEdge{
			{From: "CYOW_GATE12", To: "CYOW_A1", Taxiway: "C"},
			{From: "CYOW_A1", To: "CYOW_H07", Taxiway: "A"},
			{From: "CYOW_A1", To: "CYOW_A2", Taxiway: "A"},
			{From: "CYOW_A2", To: "CYOW_H14", Taxiway: "A"},
			{From: "CYOW_H14", To: "CYOW_A3", Taxiway: "A"},
			{From: "CYOW_A3", To: "CYOW_A4", Taxiway: "A"},
			{From: "CYOW_A4", To: "CYOW_H25", Taxiway: "B"},
		},
	}
}

func at(where string) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], OnGround: true,
	}}
}

func effect(t *testing.T, effects []contract.CoordinationEffect, kind string) contract.CoordinationEffect {
	t.Helper()
	for _, candidate := range effects {
		if candidate.Kind == kind {
			return candidate
		}
	}
	t.Fatalf("no %s coordination in %v", kind, effects)
	return contract.CoordinationEffect{}
}

// judgement and sequence are the language stub these scenarios use: fixed
// readings in order, so the exchange under test is controller policy and not a
// model.
type judgement struct {
	Intent     string            `json:"intent"`
	Confidence float64           `json:"confidence"`
	Slots      map[string]string `json:"slots"`
	// Verdict answers the shared readback check, for a turn that is one.
	Verdict string `json:"verdict,omitempty"`
}

type sequence struct {
	turns []judgement
	spoke int
}

func (s *sequence) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	turn := judgement{Intent: "unknown", Confidence: 0.9}
	if s.spoke < len(s.turns) {
		turn = s.turns[s.spoke]
		s.spoke++
	}
	if turn.Slots == nil {
		turn.Slots = map[string]string{}
	}
	body, err := json.Marshal(turn)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: string(body),
		Provider: "test", Model: "sequence", CompletedAt: time.Now(),
	}, nil
}

// G69/T40. A field that publishes no Ground has one controller working both
// seats on the tower's channel, and a pilot hears one person. A crossing there
// is not a hand-over: nobody says "contact Tower" or "remain this frequency",
// and the pilot reporting at the line hears the crossing clearance at once
// rather than a greeting they have to answer first.
func TestOneControllerOnACombinedFrequencyCrossesWithoutAHandover(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	towerOnly := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_TWR_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel, CombinedWith: contract.RoleTower},
		}, nil
	})
	runways := scenario.NewRunways()

	gnd, err := scenario.New(ground.New(ground.Dependencies{Model: &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"}},
	}}, Surfaces: surfaces, Stations: towerOnly}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "CYOW_TWR_GND", Facility: "CYOW", FrequencyHz: towerChannel, CombinedWith: contract.RoleTower})
	gnd.Tune(towerChannel).World(at("gate12"))

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model: &sequence{}, Surfaces: surfaces, Runways: runways, Stations: towerOnly,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold14"))

	_, err = gnd.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	gnd.World(at("hold14"))
	held, err := gnd.Pilot(context.Background(), "holding short runway one four")
	require.NoError(t, err)
	assert.Nil(t, held.Transmission)
	offer := effect(t, held.Coordination, "ground.handoff")
	var payload map[string]any
	require.NoError(t, json.Unmarshal(offer.Payload, &payload))
	assert.Equal(t, true, payload["sameFrequency"])
	assert.Equal(t, true, payload["ready"], "the pilot has already called at the line")

	// Tower clears them across in the same breath as it takes them.
	crossing, err := twr.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, Payload: offer.Payload,
	})
	require.NoError(t, err)
	require.NotNil(t, crossing.Transmission)
	assert.Equal(t, "TEST123, cross runway one four.", crossing.Transmission.Text)
	assert.NotContains(t, crossing.Transmission.Text, "go ahead")
	acceptance := effect(t, crossing.Coordination, "tower.handoff_accepted")

	// And Ground, which would have said "contact Tower", says nothing.
	sent, err := gnd.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: acceptance.Kind, From: acceptance.From, To: acceptance.To, Payload: acceptance.Payload,
	})
	require.NoError(t, err)
	assert.Nil(t, sent.Transmission)
}

// The departure half: a pilot ready at the line is cleared, not greeted.
func TestOneControllerOnACombinedFrequencyClearsTheReadyDeparture(t *testing.T) {
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	towerOnly := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_TWR_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel, CombinedWith: contract.RoleTower},
		}, nil
	})
	gnd, err := scenario.New(ground.New(ground.Dependencies{Model: &sequence{turns: []judgement{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"}},
	}}, Surfaces: surfaces, Stations: towerOnly}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "CYOW_TWR_GND", Facility: "CYOW", FrequencyHz: towerChannel, CombinedWith: contract.RoleTower})
	gnd.Tune(towerChannel).World(at("gate12"))

	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model: &sequence{}, Surfaces: surfaces, Runways: scenario.NewRunways(), Stations: towerOnly,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold14"))

	_, err = gnd.Pilot(context.Background(), "taxi runway one four")
	require.NoError(t, err)
	gnd.World(at("hold14"))
	held, err := gnd.Pilot(context.Background(), "ready for departure runway one four")
	require.NoError(t, err)
	assert.Nil(t, held.Transmission)
	offer := effect(t, held.Coordination, "ground.handoff")

	cleared, err := twr.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: offer.Kind, From: offer.From, To: offer.To, Payload: offer.Payload,
	})
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	t.Log(cleared.Transmission.Text)
	assert.Contains(t, cleared.Transmission.Text, "runway one four")
	assert.NotContains(t, cleared.Transmission.Text, "go ahead")
	assert.NotContains(t, cleared.Transmission.Text, "remain this frequency")
}

// G-1 and T-1 (docs/architecture/exploration.md): a crossing flown by button.
//
// Ground lends the aircraft to Tower to cross 14 and tells the pilot to
// contact Tower, so the cockpit is offered Tower's channel (G-1). The pilot
// asks Tower to cross by the button that says so, Tower crosses it and sends
// it back to Ground, and when Ground sends it on to depart from
// 25, Tower takes it back as its own and offers "ready for departure" (T-1):
// with the earlier hand-back still on record it offered nothing a pilot could
// press.
func TestACrossingFlownByButtonReachesTheDepartureRunway(t *testing.T) {
	ctx := context.Background()
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	stations := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		}, nil
	})
	runways := scenario.NewRunways()
	gnd, err := scenario.New(ground.New(ground.Dependencies{
		Model: &sequence{turns: []judgement{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		}},
		Surfaces: surfaces, Stations: stations,
	}))
	require.NoError(t, err)
	gnd.Station(contract.StationView{ID: "CYOW_GND", Facility: "CYOW", FrequencyHz: groundChannel})
	gnd.Tune(groundChannel).World(at("gate12"))
	twr, err := scenario.New(tower.New(tower.Dependencies{
		Model: &contract.AbsentModel{}, Surfaces: surfaces, Runways: runways, Stations: stations,
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold14"))
	carry := func(to *scenario.Harness, effect contract.CoordinationEffect) contract.Outcome {
		t.Helper()
		result, err := to.Coordination(ctx, contract.CoordinationEvent{
			Kind: effect.Kind, From: effect.From, To: effect.To, Payload: effect.Payload,
		})
		require.NoError(t, err)
		return result.Outcome
	}

	_, err = gnd.Pilot(ctx, "gate twelve, taxi runway two five")
	require.NoError(t, err)
	require.NoError(t, gnd.Played(ctx), "the pilot hears it before reading it back")
	key, owed := gnd.ReadbackKey(ctx)
	require.True(t, owed)
	_, err = gnd.Press(ctx, key)
	require.NoError(t, err)

	gnd.World(at("hold14"))
	held, err := gnd.Press(ctx, "holding_short")
	require.NoError(t, err)
	accepted := carry(twr, effect(t, held.Coordination, "ground.handoff"))
	lent := carry(gnd, effect(t, accepted.Coordination, "tower.handoff_accepted"))
	require.NotNil(t, lent.Transmission)
	assert.Contains(t, lent.Transmission.Text, "contact Tower")
	menu, _, err := gnd.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, towerChannel, menu.NextFrequencyHz, "G-1: the channel the pilot was told to contact")

	crossing, err := twr.Press(ctx, "request_crossing")
	require.NoError(t, err)
	require.NotNil(t, crossing.Transmission)
	assert.Equal(t, "TEST123, cross runway one four.", crossing.Transmission.Text)
	twr.World(at("on1432"))
	_, err = twr.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	twr.World(at("hold25"))
	done, err := twr.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	carry(gnd, effect(t, done.Coordination, "tower.handoff"))

	// Back on Ground at the 25 line: the continued taxi is said now the pilot
	// is here to hear it, read back, and the report at the line hands the
	// aircraft on, each transmission played before the next press.
	gnd.World(at("hold25"))
	var offer *contract.CoordinationEffect
	for presses := 0; offer == nil && presses < 4; presses++ {
		require.NoError(t, gnd.Played(ctx), "the pilot hears it before reading it back")
		key, owed := gnd.ReadbackKey(ctx)
		if !owed {
			key = "holding_short"
		}
		result, err := gnd.Press(ctx, key)
		require.NoError(t, err)
		if result.Transmission != nil {
			_, err = gnd.Delivery(ctx, contract.DeliveryResult{TransmissionID: result.Transmission.ID, Delivered: true})
			require.NoError(t, err)
		}
		for _, candidate := range result.Coordination {
			if candidate.Kind == "ground.handoff" {
				offer = &candidate
			}
		}
	}
	require.NotNil(t, offer, "Ground offers the aircraft to Tower to depart")
	taken := carry(twr, *offer)
	carry(gnd, effect(t, taken.Coordination, "tower.handoff_accepted"))

	menu, _, err = twr.Menu(ctx)
	require.NoError(t, err)
	item, offered := menu.Offered("ready_departure")
	require.True(t, offered, "T-1: Tower has the aircraft again, at its runway")
	assert.Contains(t, item.Sentence, "runway 25")
	cleared, err := twr.Press(ctx, "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// T-2 (docs/architecture/exploration.md). A takeoff clearance that did not
// play is withdrawn and the runway given back. The pilot's "say again" is a
// request for it, and the clearance said again is a clearance: the runway is
// held for them before the words are spoken, as it was the first time.
// Recited from the conversation, it cleared an aircraft for takeoff onto a
// runway nobody held for it.
func TestSayAgainForAnUnheardTakeoffClearanceHoldsTheRunway(t *testing.T) {
	ctx := context.Background()
	surfaces := contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		return cyow(), airport == "CYOW", nil
	})
	runways := scenario.NewRunways()
	var lastSaid string
	twr, err := scenario.New(tower.New(tower.Dependencies{
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "25"}, true, nil
		}),
		Model: &contract.AbsentModel{}, Surfaces: surfaces, Runways: runways,
		Exchanges: contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
			return []contract.Exchange{{By: contract.RoleTower, Controller: lastSaid}}, nil
		}),
	}))
	require.NoError(t, err)
	twr.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel})
	twr.Tune(towerChannel).World(at("hold25"))

	cleared, err := twr.Press(ctx, "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	lastSaid = cleared.Transmission.Text
	_, err = twr.Delivery(ctx, contract.DeliveryResult{TransmissionID: cleared.Transmission.ID, Reason: "not_played"})
	require.NoError(t, err)
	_, held := runways.Held("CYOW", "07/25")
	require.False(t, held, "a clearance nobody heard holds no runway")

	again, err := twr.Press(ctx, contract.SayAgainKey)
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cleared for takeoff")
	assert.Equal(t, contract.CategoryClearance, again.Transmission.Category, "it is a clearance, not a recital")
	standing, held := runways.Held("CYOW", "07/25")
	require.True(t, held, "the runway is held before the clearance is said again")
	assert.Equal(t, "flight-1", standing.FlightID)
}
