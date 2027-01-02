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

// taxiingToTwoFive hears a taxi request for runway 25, whose route crosses
// runway 14, and then these turns.
func taxiingToTwoFive(follow ...judgementStub) *speaking {
	return taxiingToTwoFiveSaying(readbackVerdict{}, follow...)
}

// taxiingToTwoFiveSaying is taxiingToTwoFive with the shared readback check's
// verdict given.
func taxiingToTwoFiveSaying(verdict readbackVerdict, follow ...judgementStub) *speaking {
	return &speaking{readback: verdict, turns: append([]judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
	}, follow...)}
}

// atTheHold is an aircraft cleared to runway 25 and stopped at runway 14.
func atTheHold(t *testing.T, model *speaking) *scenario.Harness {
	t.Helper()
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	h.World(at("hold14"))
	return h
}

// askingToCross is atTheHold after the pilot has requested the crossing.
func askingToCross(t *testing.T) *scenario.Harness {
	t.Helper()
	h := atTheHold(t, taxiingToTwoFive(judgementStub{
		Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"},
	}))
	_, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	return h
}

// Ground neither clears a crossing nor relays one. The aircraft goes to Tower.
func TestGroundNeverClearsACrossingOnItsOwnAuthority(t *testing.T) {
	h := atTheHold(t, taxiingToTwoFive(judgementStub{
		Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"},
	}))
	result, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission,
		"nothing is said until Tower agrees to take them (7110.65 2-1-14)")

	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "ground.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleGround, result.Coordination[0].From)
	assert.Equal(t, contract.RoleTower, result.Coordination[0].To)
	var asked map[string]any
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &asked))
	assert.Equal(t, "14", asked["runway"])
	assert.Equal(t, "crossing", asked["purpose"],
		"a departure is a transfer and a crossing is a loan: only one expects the aircraft back")
	assert.Equal(t, "25", asked["destination"], "where the taxi was going when it was interrupted")
	assert.Equal(t, false, asked["anotherCrossing"], "no other runway on the way to 25")
}

// If Tower refuses, the aircraft stays at the hold line. The pilot is told
// nothing, because they were never told they were going anywhere.
func TestARefusedCrossingHandoffLeavesTheAircraftShort(t *testing.T) {
	h := askingToCross(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_refused", "14"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	state := groundState(t, h)
	assert.Empty(t, state.AwayAtTower, "not lent out")
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "14", state.Taxi.HoldShort, "and still holding short of it")
}

// Arriving at a runway in the way offers the aircraft to Tower whether or not
// the pilot says anything.
func TestHoldingShortOfARunwayInTheWayHandsTheAircraftToTower(t *testing.T) {
	h := atTheHold(t, taxiingToTwoFive())

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "ground.handoff", result.Coordination[0].Kind)
	var asked map[string]any
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &asked))
	assert.Equal(t, "14", asked["runway"], "the runway in the way, not the destination")
	assert.Equal(t, "crossing", asked["purpose"])
	assert.Equal(t, "25", asked["destination"])
}

func TestHoldingShortOfTheDepartureRunwayHandsTheAircraftToTower(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "07"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	h.World(at("hold07"))
	offered, err := h.Pilot(context.Background(), "holding short runway zero seven")
	require.NoError(t, err)
	// The aircraft is offered to Tower and nothing is said to the pilot yet.
	assert.Nil(t, offered.Transmission)
	require.Len(t, offered.Coordination, 1)
	assert.Equal(t, "ground.handoff", offered.Coordination[0].Kind)
	assert.Equal(t, "07", groundState(t, h).OfferedToTower)
	assert.False(t, groundState(t, h).HandedToTower, "offered is not handed over")

	// Tower takes it, and only then is the pilot sent.
	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Tower one one eight point eight.", result.Transmission.Text)
	assert.True(t, groundState(t, h).HandedToTower)
}

// Where a field has several Tower positions and nothing to tell them apart, the
// first one published is named.
func TestAFieldWithSeveralTowersIsNamedWithTheFirstChannel(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "07"}},
	}}
	crowded := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "FAA_COMPLEX_TWR", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "FAA_COMPLEX_TWR_2", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: 119400000},
		}, nil
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Surfaces: surfaces(), Stations: crowded,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("gate12"))

	_, err = h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	h.World(at("hold07"))
	_, err = h.Pilot(context.Background(), "holding short runway zero seven")
	require.NoError(t, err)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Tower one one eight point eight.", result.Transmission.Text)
}

func TestAircraftOnARunwayItWasToldToHoldShortOfGetsOneSafetyAlert(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	h.World(at("hold07"))
	arrived, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	// At the runway it was taxied to, the aircraft is where it was told to be,
	// so this is not an incursion. It is offered to Tower first, and nothing is
	// said yet.
	assert.Nil(t, arrived.Transmission)
	assert.Equal(t, "07", groundState(t, h).OfferedToTower)

	// No Tower answers in this scenario, so the wait runs out and the aircraft
	// is sent rather than left at the line.
	sent, err := h.TimerID(context.Background(), "handoff:07", "ground.handoff_overdue")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
	assert.NotEqual(t, contract.CategorySafetyAlert, sent.Transmission.Category)

	h.World(at("on0725"))
	alert, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	assert.Equal(t, contract.CategorySafetyAlert, alert.Transmission.Category)
	assert.Equal(t, "TEST123, hold position. Hold short of runway zero seven.", alert.Transmission.Text)
	assert.Equal(t, "07", groundState(t, h).AlertedRunway)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "one alert per incursion, not one per telemetry tick")

	h.World(at("gate12"))
	offRunway, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, offRunway.Transmission)
	assert.Empty(t, groundState(t, h).AlertedRunway, "properly clear again rearms the alert")
}

func TestProgressiveTaxiStepsFromWhereTheAircraftActuallyIs(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "progressive_request", Confidence: 0.93},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	started, err := h.Pilot(context.Background(), "we're unfamiliar, request progressive")
	require.NoError(t, err)
	require.NotNil(t, started.Transmission)
	assert.Equal(t, "TEST123, continue on Charlie, then Alpha.", started.Transmission.Text)
	assert.True(t, groundState(t, h).Progressive)

	h.World(at("a4"))
	advanced, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, advanced.Transmission)
	assert.Equal(t, "TEST123, continue on Bravo to runway two five.", advanced.Transmission.Text)

	same, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, same.Transmission, "an aircraft that has not moved is already following the last step")
	assert.Equal(t, "ground_progressive_step_unchanged", same.NoActionReason)
}

func TestProgressiveWithNothingToFollowAsksForADestination(t *testing.T) {
	h := complexGround(t, judging("progressive_request", 0.93, nil))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "request progressive")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say destination.", result.Transmission.Text)
}

func TestWorldChangeForAnAircraftOnAnotherFrequencyDecidesNothing(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	h.Tune(118800000)
	h.World(at("on0725"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_ground_frequency", result.NoActionReason)
}

// One departure in order, from the first call at the gate to Tower. There are
// two handoffs, because the runway in the way is Tower's too and the aircraft
// is lent out to cross it and given back.
func TestOneDepartureFromTheGateToTower(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.96},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.94, Slots: map[string]string{
			"callsign": "test 123", "destination": "runway 25", "route": "charlie alpha bravo", "hold_short": "14",
		}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
			"callsign": "test 123", "destination": "runway 25", "hold_short": "25",
		}},
		{Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"}},
	}})
	ctx := context.Background()

	steps := []struct {
		pilot string
		tower *contract.CoordinationEvent
		where string
		want  string
	}{
		{pilot: "ground, test one two three, gate twelve", where: "gate12",
			want: "TEST123, Ground, go ahead."},
		{pilot: "taxi runway two five", where: "gate12",
			want: "TEST123, taxi to runway two five via Charlie, Alpha, Bravo, hold short of runway one four."},
		{pilot: "runway two five, charlie alpha bravo, hold short one four, test one two three", where: "a1",
			want: "TEST123, readback correct."},
		// The runway in the way is Tower's, and so is the aircraft while it
		// crosses. Ground offers it and says nothing until Tower accepts.
		{pilot: "holding short runway one four", where: "hold14", want: ""},
		{tower: towerSays("tower.handoff_accepted", "14"), where: "hold14",
			want: "TEST123, contact Tower one one eight point eight."},
		// Tower clears the crossing on its own frequency and hands the aircraft
		// back with the runway behind it.
		{tower: towerSays("tower.handoff", "14"), where: "a3",
			want: "TEST123, continue taxi to runway two five, hold short of runway two five."},
		{pilot: "continue to two five, hold short two five, test one two three", where: "a3",
			want: "TEST123, readback correct."},
		// The hold short report offers the aircraft to Tower, and nothing is
		// said until Tower accepts.
		{pilot: "holding short runway two five", where: "hold25", want: ""},
		{tower: towerSays("tower.handoff_accepted", "25"), where: "hold25",
			want: "TEST123, contact Tower one one eight point eight."},
	}
	for i, step := range steps {
		h.World(at(step.where))
		var spoken *contract.Transmission
		if step.tower != nil {
			outcome, err := h.Coordination(ctx, *step.tower)
			require.NoError(t, err, "step %d", i)
			spoken = outcome.Transmission
		} else {
			outcome, err := h.Pilot(ctx, step.pilot)
			require.NoError(t, err, "step %d", i)
			spoken = outcome.Transmission
		}
		if step.want == "" {
			assert.Nil(t, spoken, "step %d spoke when it should have waited", i)
			continue
		}
		require.NotNil(t, spoken, "step %d said nothing", i)
		assert.Equal(t, step.want, spoken.Text, "step %d", i)
	}

	state := groundState(t, h)
	assert.True(t, state.ContactEstablished)
	assert.True(t, state.HandedToTower, "gone for the departure, which is a transfer")
	assert.Empty(t, state.AwayAtTower, "and not away for a crossing, which is a loan")
	assert.Equal(t, uint64(6), state.PilotTurns)
}

// A pilot who asks to taxi without naming a runway is given the one the field
// is using.
func TestADepartureWithNoRunwayIsTaxiedToTheOneInUse(t *testing.T) {
	using := contract.ConfigurationFunc(func(_ context.Context, airport string) (contract.RunwayInUse, bool, error) {
		assert.Equal(t, "FAA-COMPLEX", airport)
		return contract.RunwayInUse{Runway: "25", Reason: "most into wind"}, true, nil
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.95, nil),
		Surfaces: surfaces(), Stations: stations(), Field: using,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("gate12"))

	result, err := h.Pilot(context.Background(), "gate twelve, ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway two five")

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "25", state.Taxi.Destination)
}

// Where flows and weather give no runway in use, the pilot is asked.
func TestAFieldWithNoAnswerStillAsksThePilot(t *testing.T) {
	silent := contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{}, false, nil
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.95, nil),
		Surfaces: surfaces(), Stations: stations(), Field: silent,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("gate12"))

	result, err := h.Pilot(context.Background(), "ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say destination.", result.Transmission.Text)
	assert.Nil(t, groundState(t, h).Taxi)
}

// An arrival is going to a stand, not to the runway in use.
func TestAnArrivalIsNotTaxiedToTheRunwayInUse(t *testing.T) {
	using := contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "25"}, true, nil
	})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.9, map[string]string{"destination": "the gate"}),
		Surfaces: surfaces(), Stations: stations(), Field: using,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("hold25"))

	result, err := h.Pilot(context.Background(), "clear of two five, taxi to the gate")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "runway two five",
		"an aircraft asking for a stand is not asking for the departure runway")
}

// At a simulated Miami FFT2676 was bound for gate F12 and stopped short of runway 12 after its
// landing. Ground offered it to Tower for departure, and it took off again.
func TestAStandNumberedLikeTheRunwayInTheWayIsNoDeparture(t *testing.T) {
	surface := faaComplex()
	surface.Nodes = append(surface.Nodes, contract.SurfaceNode{ID: "FAA_COMPLEX_B14", Kind: contract.SurfaceParking, Name: "B14",
		LatitudeDeg: 39.0100, LongitudeDeg: -103.9780})
	surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: "FAA_COMPLEX_A4", To: "FAA_COMPLEX_B14"})
	h := groundGiven(t, ground.Dependencies{
		Model:    judging("taxi_request", 0.95, map[string]string{"destination": "B14"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
		Stations: stations(),
	})
	taxi := issuedTaxi(t, h, at("a1"))
	require.Equal(t, "B14", taxi.Destination)
	require.False(t, taxi.DestinationRunway)
	require.Equal(t, "14", taxi.HoldShort)

	result, err := h.World(at("hold14")).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	var asked map[string]any
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &asked))
	assert.Equal(t, "14", asked["runway"])
	assert.Equal(t, "crossing", asked["purpose"])
}
