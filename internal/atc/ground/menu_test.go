package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// From gate to hold short by button, on a console with no model: the taxi
// request, its readback, the report at the runway and the handoff to Tower.
func TestATaxiIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("gate12"))

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "taxi_departure", menu.Items[0].Key)
	assert.Equal(t, "Request taxi", menu.Items[0].Label)
	assert.Equal(t, "Ground, TEST123, request taxi, runway 14", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "taxi_departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway one four")
	assert.True(t, result.Transmission.RequiresReadback)

	h.Scene(ctx, "2-ground")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed, "a taxi instruction is owed back")
	_, err = h.Press(ctx, key)
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.ReadBack)
	_, owed = h.ReadbackKey(ctx)
	assert.False(t, owed, "nothing is owed once it is read back")

	h.World(at("hold14"))
	offered2, err := h.Press(ctx, "holding_short")
	require.NoError(t, err)
	assert.Nil(t, offered2.Transmission)
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)

	_, err = h.Coordination(ctx, *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.NotZero(t, menu.NextFrequencyHz, "the cockpit is offered Tower's channel")
	h.Scene(ctx, "2b-ground-handoff")
}

func TestRequestTaxiOffersRunwayChoicesWithoutAnActiveRunway(t *testing.T) {
	ctx := t.Context()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "")
	h.World(at("gate12"))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, menu.Items)
	taxi := menu.Items[0]
	assert.Equal(t, "taxi_departure", taxi.Key)
	assert.Equal(t, "Request taxi", taxi.Label)
	require.NotEmpty(t, taxi.Options)
	_, offered := menu.Offered(taxi.Key)
	assert.False(t, offered, "the pilot chooses a runway before making a call")

	result, err := h.Press(ctx, "taxi_runway:14")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway one four")
	assert.True(t, result.Transmission.RequiresReadback)
}

// Clear of the runway after landing, taxi to the gate is the first button,
// ahead of a taxi back out to a runway.
func TestOffTheRunwayTheGateIsTheFirstCall(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("hold07"))

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "taxi_gate", menu.Items[0].Key)
	assert.True(t, menu.Items[0].Expected)
	_, out := menu.Offered("taxi_departure")
	assert.True(t, out, "a runway is still offered")
}

// "Taxi to the gate" by button names no gate, and a pilot using buttons cannot
// answer "say gate", so Ground gives one the aircraft fits.
func TestTaxiToTheGateByButtonIsGivenAGate(t *testing.T) {
	ctx := context.Background()
	book := &standBook{holds: map[string]contract.StandHold{}}
	h := gatedGround(t, &contract.AbsentModel{}, book)
	h.World(landedAs("A319"))

	result, err := h.Press(ctx, "taxi_gate")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to Gate")
	assert.NotEmpty(t, groundState(t, h).Stand)
}

// A taxi to the gate ends when the aircraft stops on the stand it was sent to.
// No instruction is then in force and the next taxi is offered
// (docs/architecture/exploration.md).
func TestATaxiToTheGateEndsAtTheGate(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("hold07"))

	result, err := h.Press(ctx, "taxi_gate")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "taxi to Gate 12")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	_, err = h.Press(ctx, key)
	require.NoError(t, err)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("taxi_departure")
	assert.False(t, offered, "still taxiing in")

	h.World(at("gate12"))
	parked, err := h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, parked.Transmission, "arriving says nothing")
	assert.Nil(t, groundState(t, h).Taxi, "the taxi is done")
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, offered = menu.Offered("taxi_departure")
	assert.True(t, offered, "parked, the pilot can ask for a runway again")
	for _, item := range menu.Items {
		assert.False(t, item.Expected, "just parked, no call is expected: %s (#1293)", item.Key)
	}
}

// Stopping near the stand but short of it does not end the taxi, so the gate, a
// pushback or a departure taxi is not offered.
func TestATaxiToTheGateDoesNotEndStoppedShortOfTheStand(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("hold07"))

	result, err := h.Press(ctx, "taxi_gate")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "taxi to Gate 12")
	require.NoError(t, h.Played(ctx))
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	_, err = h.Press(ctx, key)
	require.NoError(t, err)

	short := at("gate12")
	short.Ownship.LatitudeDeg += 0.001 // about 110 m short of the stand, stopped
	h.World(short)
	_, err = h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.NotNil(t, groundState(t, h).Taxi, "stopped short of the stand is still taxiing in")
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("taxi_departure")
	assert.False(t, offered, "an arrival short of its gate is not offered a runway")
}

// A taxi instruction that did not play is withdrawn with its pavement. "Say
// again" then issues the taxi again, in force and watched, instead of repeating
// the words of one that is not (docs/architecture/exploration.md).
func TestSayAgainForAnUnheardTaxiIssuesItAgain(t *testing.T) {
	ctx := context.Background()
	var lastSaid string
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: &contract.AbsentModel{}, Surfaces: surfaces(), Stations: stations(), Field: working("14"),
		Exchanges: contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
			return []contract.Exchange{{By: contract.RoleGround, Controller: lastSaid}}, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("gate12"))

	taxi, err := h.Press(ctx, "taxi_departure")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)
	lastSaid = taxi.Transmission.Text
	_, err = h.Delivery(ctx, contract.DeliveryResult{TransmissionID: taxi.Transmission.ID, Reason: "not_played"})
	require.NoError(t, err)
	require.Nil(t, groundState(t, h).Taxi, "a taxi nobody heard was never issued")

	again, err := h.Press(ctx, contract.SayAgainKey)
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "taxi to runway one four")
	assert.True(t, again.Transmission.RequiresReadback, "an instruction, not a recital")
	require.NotNil(t, groundState(t, h).Taxi, "the taxi is in force again")
}

// The readback is offered once the taxi has played. The cockpit's delivery
// report and the readback press reach Ground by different paths, so a press
// that arrives first is still a readback and not a "say again".
func TestTheReadbackIsOfferedOncePlayedAndTakenEitherWay(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("gate12"))
	taxi, err := h.Press(ctx, "taxi_departure")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)

	_, owed := h.ReadbackKey(ctx)
	assert.False(t, owed, "not offered before it has played")

	item := readback.Item(readback.Instruction{Text: taxi.Transmission.Text}, "TEST123")
	read, err := h.PressStale(ctx, item.Key, item.Sentence)
	require.NoError(t, err)
	if read.Transmission != nil {
		assert.NotEqual(t, contract.CategorySayAgain, read.Transmission.Category, read.Transmission.Text)
	}
	assert.True(t, groundState(t, h).Taxi.ReadBack, "the press is the readback, ack or no ack yet")
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("gate12"))
	_, err := h.Press(context.Background(), "taxi_departure")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// The pilot may ask for a runway other than the one in use.
func TestAnotherRunwayIsPickedByButton(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(at("gate12"))
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	var other contract.MenuItem
	for _, item := range menu.Items {
		if item.Key == "taxi_runway" {
			other = item
		}
	}
	require.NotEmpty(t, other.Options, "%v", menu.Items)
	for _, option := range other.Options {
		assert.NotEqual(t, "taxi_runway:14", option.Key, "the runway in use has its own button")
	}
	result, err := h.Press(ctx, other.Options[0].Key)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway")
}

// Where the aircraft is away from any stand and has no taxi, the filed plan
// shows whether it is departing or arriving, so a departure is offered the taxi
// out and not the gate.
func TestADepartureAwayFromItsStandIsOfferedTheTaxiOut(t *testing.T) {
	ctx := context.Background()
	for name, plan := range map[string]struct {
		plan contract.FlightPlan
		want string
	}{
		"filed out of here": {contract.FlightPlan{Origin: "FAA-COMPLEX", Destination: "CYYC"}, "taxi_departure"},
		"filed to here":     {contract.FlightPlan{Origin: "CYYC", Destination: "FAA-COMPLEX"}, "taxi_gate"},
		"a local flight":    {contract.FlightPlan{Origin: "FAA-COMPLEX", Destination: "FAA-COMPLEX"}, "taxi_gate"},
	} {
		t.Run(name, func(t *testing.T) {
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model: &contract.AbsentModel{}, Surfaces: surfaces(), Stations: stations(), Field: working("14"),
				Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
					return plan.plan, true, nil
				}),
			}))
			require.NoError(t, err)
			h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
			h.Tune(groundChannel).World(at("hold07"))

			menu, offered, err := h.Menu(ctx)
			require.NoError(t, err)
			require.True(t, offered)
			require.NotEmpty(t, menu.Items)
			assert.Equal(t, plan.want, menu.Items[0].Key)
			assert.True(t, menu.Items[0].Expected)
		})
	}
}
