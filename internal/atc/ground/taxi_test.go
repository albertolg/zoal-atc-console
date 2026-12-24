package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The whole-Ground scenarios. Each one runs the production module through the
// production runner, on the synthetic FAA-COMPLEX acceptance diagram.

func TestOutboundTaxiRoutesOverTheDiagram(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "ottawa ground, test one two three, gate twelve, taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Equal(t,
		"TEST123, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
		result.Transmission.Text)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, []string{"C", "A"}, state.Taxi.Route)
	assert.Equal(t, []string{"FAA_COMPLEX_GATE12", "FAA_COMPLEX_A1", "FAA_COMPLEX_H07"}, state.Taxi.Path)
	assert.Equal(t, "07", state.Taxi.HoldShort)
	assert.True(t, state.Taxi.DestinationRunway)
	assert.False(t, state.Taxi.Inbound)
	assert.False(t, state.Taxi.ReadBack, "nothing is read back until the pilot reads it back")

	require.Len(t, result.Timers, 1)
	assert.False(t, result.Timers[0].Cancel)
	assert.Equal(t, "ground.readback_overdue", result.Timers[0].Kind)
}

func TestTaxiRouteHoldsShortOfARunwayItCrosses(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 25"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, taxi to runway two five via Charlie, Alpha, Bravo, hold short of runway one four.",
		result.Transmission.Text)
	assert.NotEqual(t, contract.CategoryClearance, result.Transmission.Category,
		"routing an aircraft across a runway is not Ground clearing it across")

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "14", state.Taxi.HoldShort)
	assert.Equal(t, "25", state.Taxi.Destination)
	assert.Empty(t, state.AwayAtTower, "Ground has not given the aircraft to anybody yet")
}

func TestTaxiInRoutesAnArrivalToItsStand(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.93, map[string]string{"destination": "gate 12"}))
	h.World(at("hold25"))

	result, err := h.Pilot(context.Background(), "clear of two five, taxi to gate twelve")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, taxi to Gate 12 via Bravo, Alpha, Charlie, hold short of runway one four.",
		result.Transmission.Text)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.True(t, state.Taxi.Inbound)
	assert.False(t, state.Taxi.DestinationRunway)
	assert.Equal(t, "14", state.Taxi.HoldShort)
}

func TestDestinationThisFieldDoesNotHaveIsAskedAboutRatherThanGuessed(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 09"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "taxi runway zero niner")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say destination.", result.Transmission.Text)
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestAnAircraftTheConsoleCannotPlaceIsAskedWhereItIs(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("offfield"))

	result, err := h.Pilot(context.Background(), "ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say position.", result.Transmission.Text)
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestAPilotWhoSaysWhereTheyAreIsBelievedWhenTelemetryIsNot(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95,
		map[string]string{"destination": "runway 07", "origin": "gate 12"}))
	h.World(at("offfield"))

	result, err := h.Pilot(context.Background(), "at gate twelve, taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
		result.Transmission.Text)
}

func TestReadbackConfirmsTheInstructionAndCancelsTheReminder(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "readback", Confidence: 0.94, Slots: map[string]string{
			"callsign": "test 123", "destination": "runway 07", "route": "charlie alpha", "hold_short": "07",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)

	result, err := h.Pilot(context.Background(), "runway zero seven, charlie alpha, hold short zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.True(t, state.Taxi.ReadBack)
	assert.True(t, state.Taxi.Heard)
}

func TestWrongHoldShortReadbackIsCorrectedWithTheWholeInstruction(t *testing.T) {
	model := &speaking{readback: readBackWrongly("hold_short", "14", "07"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.94, Slots: map[string]string{
			"callsign": "test 123", "destination": "runway 25", "route": "charlie alpha bravo", "hold_short": "07",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))

	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "runway two five, charlie alpha bravo, hold short zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, negative. taxi to runway two five via Charlie, Alpha, Bravo, hold short of runway one four.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.False(t, state.Taxi.ReadBack, "a wrong readback is not a readback")
	assert.Equal(t, "14", state.Taxi.HoldShort)
}

// taxiToZeroSeven is an aircraft given its taxi to runway 07.
func taxiToZeroSeven(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	return h, issued
}

func TestReadbackReminderIsRepeatedAndThenBounded(t *testing.T) {
	h, issued := taxiToZeroSeven(t)
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)
	timerID := groundState(t, h).Taxi.ID + ":readback"

	for attempt := 1; attempt <= 2; attempt++ {
		result, err := h.TimerID(context.Background(), timerID, "ground.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d should have been sent", attempt)
		assert.Equal(t,
			"TEST123, verify taxi instructions. taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
			result.Transmission.Text)
	}

	result, err := h.TimerID(context.Background(), timerID, "ground.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "Ground must stop repeating itself on a shared frequency")
	assert.Equal(t, "ground_readback_unacknowledged", result.NoActionReason)
	assert.Equal(t, "07", groundState(t, h).Taxi.HoldShort, "the hold short stands either way")
}

func TestInstructionTheAircraftNeverReceivedIsWithdrawn(t *testing.T) {
	h, issued := taxiToZeroSeven(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: false, Reason: "aircraft_speech_unavailable",
	})
	require.NoError(t, err)
	assert.Equal(t, "ground_taxi_instruction_not_delivered", result.NoActionReason)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)

	state := groundState(t, h)
	assert.Nil(t, state.Taxi, "an instruction nobody heard was never issued")
	assert.Equal(t, "aircraft_speech_unavailable", state.LastDeliveryFailure)
}

func TestDeliveredInstructionIsRecordedAsHeardWithoutBeingReadBack(t *testing.T) {
	h, issued := taxiToZeroSeven(t)

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.True(t, state.Taxi.Heard)
	assert.False(t, state.Taxi.ReadBack, "delivery is the radio working, not the pilot answering")
}

func TestTaxiReadbackCorrectsMissingOrWrongSuppliedElements(t *testing.T) {
	tests := []struct {
		name    string
		slots   map[string]string
		verdict readbackVerdict
		says    string
		want    string
	}{
		{
			name: "missing departure runway",
			slots: map[string]string{
				"callsign": "test 123", "route": "charlie alpha bravo", "hold_short": "14",
			},
			verdict: leftOut("destination", "runway 25"),
			says:    "charlie alpha bravo, hold short one four, test one two three",
			want:    "negative. taxi to runway two five",
		},
		{
			name: "wrong departure runway",
			slots: map[string]string{
				"callsign": "test 123", "destination": "runway 07", "route": "charlie alpha bravo", "hold_short": "14",
			},
			verdict: readBackWrongly("destination", "runway 25", "runway 07"),
			says:    "runway zero seven, charlie alpha bravo, hold short one four, test one two three",
			want:    "negative. taxi to runway two five",
		},
		{
			name: "wrong supplied route",
			slots: map[string]string{
				"callsign": "test 123", "destination": "runway 25", "route": "charlie bravo", "hold_short": "14",
			},
			verdict: readBackWrongly("route", "Charlie Alpha Bravo", "Charlie Bravo"),
			says:    "runway two five, charlie bravo, hold short one four, test one two three",
			want:    "negative. taxi to runway two five",
		},
		{
			// The identity rule is Ground's own and is asked before the shared
			// check, so this one never reaches a verdict.
			name: "missing callsign",
			slots: map[string]string{
				"destination": "runway 25", "route": "charlie alpha bravo", "hold_short": "14",
			},
			says: "runway two five, charlie alpha bravo, hold short one four",
			want: "verify callsign",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			model := &speaking{readback: test.verdict, turns: []judgementStub{
				{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
				{Intent: "readback", Confidence: 0.94, Slots: test.slots},
			}}
			h := complexGround(t, model)
			h.World(at("gate12"))
			_, err := h.Pilot(context.Background(), "taxi runway two five")
			require.NoError(t, err)
			before := groundState(t, h).Taxi.ID

			result, err := h.Pilot(context.Background(), test.says)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, test.want)
			state := groundState(t, h)
			assert.False(t, state.Taxi.ReadBack)
			if test.name == "missing callsign" {
				assert.Equal(t, before, state.Taxi.ID, "identity verification does not replace the instruction")
				assert.Empty(t, result.Timers)
			} else {
				assert.NotEqual(t, before, state.Taxi.ID)
				require.Len(t, result.Timers, 2)
				assert.True(t, result.Timers[0].Cancel)
				assert.False(t, result.Timers[1].Cancel)
			}
		})
	}
}

func TestWrongSuppliedParkingDestinationIsCorrected(t *testing.T) {
	model := &speaking{readback: readBackWrongly("destination", "Gate 12", "north ramp"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "gate 12"}},
		{Intent: "readback", Confidence: 0.94, Slots: map[string]string{
			"callsign": "test 123", "destination": "north ramp", "route": "bravo alpha charlie", "hold_short": "14",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("hold25"))
	_, err := h.Pilot(context.Background(), "clear of two five, taxi to gate twelve")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(),
		"north ramp via bravo alpha charlie, hold short one four, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, negative. taxi to Gate 12 via Bravo, Alpha, Charlie, hold short of runway one four.",
		result.Transmission.Text)
	assert.False(t, groundState(t, h).Taxi.ReadBack)
}

func TestSupersededTaxiReadbackTimerCannotRemindForTheNewInstruction(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	first, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.Len(t, first.Timers, 1)
	oldTimerID := first.Timers[0].ID

	second, err := h.Pilot(context.Background(), "amend that, taxi runway two five")
	require.NoError(t, err)
	require.Len(t, second.Timers, 2)
	assert.Equal(t, oldTimerID, second.Timers[0].ID)
	assert.True(t, second.Timers[0].Cancel)
	current := groundState(t, h).Taxi.ID

	stale, err := h.TimerID(context.Background(), oldTimerID, "ground.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission)
	assert.Equal(t, "ground_stale_readback_timer", stale.NoActionReason)
	state := groundState(t, h)
	assert.Equal(t, current, state.Taxi.ID)
	assert.Zero(t, state.Taxi.Reminders)
}

// A route that starts on a segment the field never named is the live-flight
// bug in G32: phraseology dropped the blank leg when it spoke the instruction,
// the stored route kept it, and a pilot reading back exactly the two taxiways
// they were given was answered "negative" every time, indefinitely.
func TestRouteOffAnUnnamedRampLinkIsWhatThePilotCanReadBack(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.94, Slots: map[string]string{
			"callsign": "test 123", "destination": "runway 25", "route": "alpha bravo", "hold_short": "14",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("nramp"))

	issued, err := h.Pilot(context.Background(), "north ramp, taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	assert.Equal(t,
		"TEST123, taxi to runway two five via Alpha, Bravo, hold short of runway one four.",
		issued.Transmission.Text)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, []string{"A", "B"}, state.Taxi.Route,
		"the stored route is the taxiways Ground actually said, with no leg the pilot was never given")

	result, err := h.Pilot(context.Background(), "runway two five, alpha bravo, hold short one four, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct.", result.Transmission.Text)
	assert.True(t, groundState(t, h).Taxi.ReadBack)
}

// A pilot already across the runway they were told to hold short of is not
// corrected back to the hold line. Replaying AC21, the aircraft crossed 15R
// while still changing to Ground and said so; Ground answered "negative" and
// the hold short again, which is an instruction the aeroplane cannot follow.
// The rest of the route is what they get.
func TestAReadbackFromBeyondTheHoldResumesTheTaxi(t *testing.T) {
	model := &speaking{readback: leftOut("hold_short", "14"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.9, Slots: map[string]string{"callsign": "test 123"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.Equal(t, "14", groundState(t, h).Taxi.HoldShort)

	// Halfway down a long leg, hundreds of metres from any node, which is
	// where the aircraft at CYYZ was.
	h.World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:  (places["a3"][0] + places["a4"][0]) / 2,
		LongitudeDeg: (places["a3"][1] + places["a4"][1]) / 2,
		OnGround:     true,
	}})
	result, err := h.Pilot(context.Background(), "test one two three already crossed runway one four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "continue taxi to runway two five")
	assert.NotContains(t, result.Transmission.Text, "one four")
	assert.NotContains(t, result.Transmission.Text, "negative")

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.NotEqual(t, "14", state.Taxi.HoldShort, "that hold is spent")
	assert.Equal(t, "25", state.Taxi.Destination)
}

// Still short of the runway, the same readback is corrected as before.
func TestAReadbackShortOfTheHoldIsStillCorrected(t *testing.T) {
	model := &speaking{readback: leftOut("hold_short", "14"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.9, Slots: map[string]string{"callsign": "test 123"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	h.World(at("a2"))
	result, err := h.Pilot(context.Background(), "taxi runway two five test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// The hold short is asked for by name (FAA JO 7110.65 3-7-2 b).
	assert.Equal(t, "TEST123, read back hold short instructions.", result.Transmission.Text)
}

// A turn the pilot made before an instruction existed is not a readback of it.
// At CYYZ two consoles worked two turns at once, and "crossed runway 15L on
// Romeo" was judged after — and against — the taxi its successor produced, then
// told "negative". The turn after the instruction is still checked.
func TestATurnSpokenBeforeTheInstructionIsNotItsReadback(t *testing.T) {
	model := &speaking{readback: leftOut("hold_short", "14"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.9, Slots: map[string]string{"callsign": "test 123"}},
		{Intent: "readback", Confidence: 0.9, Slots: map[string]string{"callsign": "test 123"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	// The second turn is already captured when the first is answered.
	h.Captured(2)
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.Equal(t, uint64(2), groundState(t, h).Taxi.IssuedAtTurn)

	early, err := h.Pilot(context.Background(), "test one two three on alpha")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission)
	assert.Equal(t, "ground_turn_predates_instruction", early.NoActionReason)

	after, err := h.Pilot(context.Background(), "taxi runway two five test one two three")
	require.NoError(t, err)
	require.NotNil(t, after.Transmission, "a turn after the instruction is still a readback")
	assert.Contains(t, after.Transmission.Text, "read back hold short instructions")
}

// Coming off the runway, its own hold line is behind the aircraft. Taxiing in
// from 06L at CYUL the pilot was told to hold short of 24R — the runway they
// had just landed on. The field here gains a runway exit near the 25 end,
// joined to the 25 hold line, so the route in passes 25's hold line (behind)
// and then 14's (ahead).
func TestTaxiingInIsNotHeldShortOfTheRunwayJustVacated(t *testing.T) {
	field := faaComplex()
	exit := contract.SurfaceNode{ID: "FAA_COMPLEX_EXIT25", Kind: contract.SurfaceTaxiway, Name: "B",
		LatitudeDeg: 39.015200, LongitudeDeg: -103.973400}
	field.Nodes = append(field.Nodes, exit)
	field.Edges = append(field.Edges, contract.SurfaceEdge{From: exit.ID, To: "FAA_COMPLEX_H25", Taxiway: "B"})
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "gate 12"}},
	}}
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: exit.LatitudeDeg, LongitudeDeg: exit.LongitudeDeg, OnGround: true,
	}})

	result, err := h.Pilot(context.Background(), "ground, test one two three, clear of the runway, taxi to gate one two")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to Gate 12")
	assert.NotContains(t, result.Transmission.Text, "runway two five", "the runway just vacated")
	assert.Contains(t, result.Transmission.Text, "hold short of runway one four", "the runway ahead")
}

// A readback already confirmed is not checked again. At CYUL "continue taxi to
// gate 12" after "readback correct" was found short of the route and answered
// "negative" with the whole taxi.
func TestSayingTheTaxiAgainAfterReadbackCorrectIsNotRechecked(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"callsign": "test 123"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"callsign": "test 123"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	correct, err := h.Pilot(context.Background(), "taxi runway two five via charlie alpha bravo, hold short one four, test one two three")
	require.NoError(t, err)
	require.Contains(t, correct.Transmission.Text, "readback correct")

	model.readback = leftOut("route", "charlie alpha")
	again, err := h.Pilot(context.Background(), "continue taxi to runway two five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "ground_already_read_back", again.NoActionReason)
}

// Out of Tokyo a readback cut off at "…Charlie one, H" had lost the hold short
// and the callsign, and was answered "verify callsign" twice (G63). The hold
// short is the one that keeps the aircraft off a runway, and it is asked for.
func TestAReadbackMissingTheHoldShortAndTheCallsignAsksForTheHoldShort(t *testing.T) {
	model := &speaking{readback: leftOut("hold_short", "14"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.9},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "taxi to runway two five via alpha, h")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, read back hold short instructions.", result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "verify callsign")
}

// A readback with every word right and no callsign is still asked who it is
// from: a correct readback from another aeroplane is not this one complying.
func TestACorrectReadbackWithoutACallsignIsStillVerified(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.9},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "taxi to runway two five, hold short of runway one four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify callsign")
}
