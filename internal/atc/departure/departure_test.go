package departure_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestRadioCheckRunsEntireDepartureSlice(t *testing.T) {
	h := ottawa(t, judging("radio_check", 0.95, nil))
	h.Flight(contract.FlightView{
		ID: "aca123", Callsign: "Air Canada one two three", ActiveFrequencyHz: departureChannel,
	})

	result, err := h.Pilot(context.Background(), "departure, Air Canada one two three, how do you read")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleDeparture, result.Transmission.Role)
	assert.Equal(t, "Air Canada one two three, readability five.", result.Transmission.Text)
	assert.False(t, departureState(t, h).Identified, "a radio check identifies nobody")
}

func TestDepartureDoesNotAddressAircraftOffFrequency(t *testing.T) {
	calls := 0
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{}, nil
	})
	h := ottawa(t, model)
	h.Tune(118800000)

	result, err := h.Pilot(context.Background(), "with you climbing five thousand")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_departure_frequency", result.NoActionReason)
	assert.Zero(t, calls, "frequency gating must happen before model invocation")
}

func TestCheckInIsRadarIdentifiedWithAPosition(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"passing_altitude_ft": "2000", "altitude_ft": "5000",
	}))
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "ottawa departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Equal(t, "TEST123, radar contact, four miles northeast of Ottawa.",
		result.Transmission.Text)

	state := departureState(t, h)
	assert.True(t, state.Identified)
	assert.Equal(t, 5000, state.ReportedAltitudeFt,
		"what the pilot says they were cleared to is not something this controller assigned")
	assert.Nil(t, state.Climb)
}

// Identification here rests on the aircraft having just left this field. An
// aircraft nowhere near it has not, whatever it says on the radio.
func TestAnAircraftTooFarOutIsNotIdentified(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "5000"}))
	h.World(out(60, 200, 8000))

	result, err := h.Pilot(context.Background(), "departure, with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact not established, say position.", result.Transmission.Text)
	assert.False(t, departureState(t, h).Identified)
}

func TestWithoutTheFieldNobodyIsIdentified(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"altitude_ft": "5000"}),
		Airspace: terminal(),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "departure, with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact not established, say position.", result.Transmission.Text)

	state := departureState(t, h)
	assert.False(t, state.Identified)
	assert.Equal(t, "no_airport_source", state.LastFieldIssue)
}

func TestAClimbInsideThisAirspaceIsIssued(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})

	result, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.Equal(t, "TEST123, climb and maintain eight thousand.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.Len(t, result.Timers, 1)
	assert.Equal(t, "departure.readback_overdue", result.Timers[0].Kind)

	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	assert.Equal(t, 8000, state.Climb.AltitudeFt)
}

// A controller may not climb an aircraft into airspace it does not own, and the
// published boundary is what decides that: it climbs it to the top of its own
// and says who gives the rest (P51).
func TestAClimbIntoTheCentresAirspaceStopsAtTheTopOfThisOne(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "23000"},
	})

	result, err := h.Pilot(context.Background(), "request flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain one two thousand, expect higher from Montreal Center.",
		result.Transmission.Text)
	require.NotNil(t, departureState(t, h).Climb)
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
}

// With no boundary to read, refusing every climb would leave every aircraft at
// the altitude it checked in with.
func TestWithNoAirspaceDataTheClimbIsStillIssued(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "5000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "23000"}},
	}}
	h := working(t, departure.Dependencies{Model: model, Airports: airports()})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "with you climbing five thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level two three zero.",
		result.Transmission.Text)
}

func TestAnImpossibleAltitudeIsNotAssigned(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "230"},
	})

	result, err := h.Pilot(context.Background(), "request two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say requested altitude.", result.Transmission.Text)
	assert.Nil(t, departureState(t, h).Climb)
}

func TestACorrectReadbackIsAcknowledgedBySayingNothing(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "8000"}},
	)
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain eight thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_readback_correct", result.NoActionReason)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)
	assert.True(t, departureState(t, h).Climb.ReadBack)
}

func TestTheWrongAltitudeReadBackIsCorrected(t *testing.T) {
	h := identifiedSaying(t, readBackWrongly("altitude", "8000", "10000"),
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "10000"}},
	)
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain one zero thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain eight thousand.", result.Transmission.Text)
	assert.False(t, departureState(t, h).Climb.ReadBack)
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftAlone(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: departureState(t, h).Climb.ID, Delivered: true})
	require.NoError(t, err)

	// By the timer's own ID, as the runtime fires it: a climb and a vector each
	// set one, and which instruction a reminder is about is what the ID says.
	overdue := departureState(t, h).Climb.ID + ":readback"
	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).
			TimerID(context.Background(), overdue, "departure.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify readback. climb and maintain eight thousand")
	}

	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), overdue, "departure.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_readback_unacknowledged", result.NoActionReason)
}

func TestAClimbTheAircraftNeverHeardIsWithdrawn(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	issued := departureState(t, h).Climb.ID

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "departure_climb_not_delivered", result.NoActionReason)
	assert.Nil(t, departureState(t, h).Climb, "the pilot is level where they were")
}

func TestTrafficIsCalledWithClockPositionAndDistance(t *testing.T) {
	h := identified(t)
	// Eleven miles ahead, four hundred feet above and in the way: inside the
	// minima in a little over two minutes, which is the proximity 2-1-21 asks
	// an advisory for, and not yet the two minutes of a safety alert.
	world := alongside(out(6, 45, 3000), "track-a", 50, 11, 3400)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.False(t, result.Transmission.RequiresReadback)
	assert.Contains(t, result.Transmission.Text, "TEST123, traffic, twelve o'clock")
	assert.Contains(t, result.Transmission.Text, "three thousand four hundred, C172.")

	state := departureState(t, h)
	assert.Equal(t, uint8(1), state.TrafficCalled)
	assert.True(t, state.Called("track-a"))
}

// Traffic that stays separated is not news (2-1-21). Out of Miami six calls
// went out in under three minutes, among them a B738 a mile away, behind, and
// passing; two miles off and twelve hundred feet above is the same.
func TestSeparatedTrafficIsNotCalled(t *testing.T) {
	h := identified(t)
	result, err := h.World(alongside(out(6, 45, 3000), "track-a", 75, 2, 4200)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_nothing_worth_calling", result.NoActionReason)
}

func TestTheSameTrafficIsNotCalledTwice(t *testing.T) {
	h := identified(t)
	world := alongside(out(6, 45, 3000), "track-a", 50, 11, 3400)
	_, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	again, err := h.Advance(time.Minute).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "departure_nothing_worth_calling", again.NoActionReason)
}

func TestTrafficWellClearIsNotCalledAtAll(t *testing.T) {
	h := identified(t)
	// Twelve miles away, and three thousand feet below. The ownship sits at the
	// five thousand it was assigned rather than above it: an aircraft inside
	// this airspace and above its clearance is asked about, and this case is
	// about the traffic.
	world := alongside(out(6, 45, 5000), "track-far", 90, 12, 2000)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_nothing_worth_calling", result.NoActionReason)
}

func TestNothingHappensOutThereBeforeTheAircraftIsIdentified(t *testing.T) {
	h := ottawa(t, judging("unknown", 0.9, nil))
	world := alongside(out(6, 45, 3000), "track-a", 75, 2, 3200)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_has_not_identified_this_aircraft", result.NoActionReason)
}

// The published boundary decides the handoff, not the distance from the field.
func TestLeavingTheTerminalAreaHandsTheAircraftToTheCentre(t *testing.T) {
	h := identified(t)
	_, err := h.Coordination(context.Background(), towerHandoff("25"))
	require.NoError(t, err)

	result, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Montreal Center one three two point eight five.",
		result.Transmission.Text)

	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "departure.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)

	state := departureState(t, h)
	assert.Equal(t, string(contract.RoleCenter), state.HandedTo)
	assert.Equal(t, "25", state.DepartureRunway)
}

func TestAnAircraftStillInTheTerminalAreaIsKept(t *testing.T) {
	h := identified(t)

	// At the level it was assigned, so the only question is the boundary. Nine
	// thousand here would be four above its clearance and inside this
	// airspace, which is a different case and has one of its own.
	result, err := h.World(out(10, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, departureState(t, h).HandedTo)
}

func TestFailedJudgementIdentifiesNobodyAndClimbsNobody(t *testing.T) {
	h := ottawa(t, contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, &assertError{}
		}))
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "departure, uh, we're with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)

	state := departureState(t, h)
	assert.False(t, state.Identified)
	assert.Nil(t, state.Climb)
}

func TestDuplicateInputDoesNotRepeatDepartureEffects(t *testing.T) {
	calls := 0
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"check_in","confidence":0.95,"slots":{"altitude_ft":"5000"}}`,
		}, nil
	})
	h := ottawa(t, language)
	h.World(out(4, 45, 2500))

	input := contract.Input{
		EventID: "same-turn", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: departureChannel},
		Station:    contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		World:      out(4, 45, 2500),
		Transcript: &contract.Transcript{Text: "with you climbing five thousand", Confidence: 1, TurnID: "same-turn"},
	}
	first, second, err := h.Twice(context.Background(), input)
	require.NoError(t, err)

	scenario.AssertRepeated(t, first, second)
	assert.Equal(t, 1, calls, "a replayed turn must not rerun policy")
}

func TestDepartureStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := departure.New(departure.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "tower.clearance_issued", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Departure must refuse to reduce another controller's event")
}

type assertError struct{}

func (*assertError) Error() string { return "model unavailable" }

// An aircraft on the ground is not traffic to one climbing out. At CYYZ the
// first three things Departure said after radar contact were a B737, a GL5T
// and a BCS3 parked behind the pilot.
func TestTrafficOnTheGroundIsNotCalledToADeparture(t *testing.T) {
	h := identified(t)
	world := alongside(out(6, 45, 1200), "parked", 75, 0.5, 0)
	world.Tracks[0].OnGround = true

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	state := departureState(t, h)
	assert.False(t, state.Called("parked"))
}

// The readback window opens after the transmission has been said, not when the
// pilot keyed up. Out of Ottawa a twenty-eight-word radar contact and climb
// was followed by "verify readback" before the cockpit had finished playing it.
func TestTheReadbackWindowAllowsForTheSaying(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	keyed := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	result, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	words := len(strings.Fields(result.Transmission.Text))
	var deadline time.Time
	for _, timer := range result.Timers {
		if timer.Kind == "departure.readback_overdue" && !timer.Cancel {
			deadline = timer.Deadline
		}
	}
	require.False(t, deadline.IsZero())
	assert.False(t, deadline.Before(keyed.Add(readbackWindow+time.Duration(words)*time.Minute/150)),
		"the window starts after the words have been said")
}
