package delivery_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Clearance void times. A field with no tower has nobody to release its
// departures, so the clearance carries its own time limit. When it passes, only
// the permission to leave is withdrawn, not the route, the level or the code.

// voidTimeWindow mirrors the package's own void window, so a scenario can step
// past a deadline the controller set for itself.
const voidTimeWindow = 10 * time.Minute

// uncontrolled is Delivery at Gatineau, which publishes a Delivery position and
// nothing else: no Tower to put anybody on the runway.
func uncontrolled(t *testing.T, turns ...judgementStub) (*scenario.Harness, *speaking, *board) {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	}}, turns...)}
	record := newBoard()
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Plans: nothingFiled(), Strips: record,
	})
	return h, model, record
}

// seenAirborne is a current report of an aircraft that has left the ground.
func seenAirborne(at time.Time) contract.WorldView {
	return contract.WorldView{
		ObservedAt: at.Add(-2 * time.Second),
		Ownship: contract.AircraftState{
			LatitudeDeg: 45.5217, LongitudeDeg: -75.5636, AltitudeFtMSL: 3000,
		},
	}
}

// voidTimer is the ID and deadline of the void timer set for the clearance in
// force.
func voidTimer(t *testing.T, h *scenario.Harness) (string, time.Time) {
	t.Helper()
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	require.False(t, state.Clearance.VoidAt.IsZero(), "no void time was issued")
	return state.Clearance.ID + ":void", state.Clearance.VoidAt
}

// The pilot of an unreleased departure is told when the clearance becomes void,
// and by when to report if still on the ground.
func TestAFieldWithNoTowerIssuesAVoidTime(t *testing.T) {
	h, _, _ := uncontrolled(t)

	text, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.False(t, clearance.VoidAt.IsZero())
	assert.Contains(t, text, "clearance void if not off by one two one zero")
	assert.Contains(t, text, "advise not later than one two four zero of intentions")
}

// A towered field releases its own departures, so its clearances carry no void
// time.
func TestAToweredFieldIssuesNoVoidTime(t *testing.T) {
	h, _, _ := readingBack(t)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.VoidAt.IsZero())
	assert.NotContains(t, state.Clearance.Text, "void")
}

// When the time passes with the aircraft still on the ground, permission to
// leave is withdrawn. The route, the level and the code still stand.
func TestAVoidTimeThatPassesWithdrawsPermissionAndNothingElse(t *testing.T) {
	h, _, _ := uncontrolled(t)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, at := voidTimer(t, h)

	result, err := h.Advance(voidTimeWindow).TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, your clearance is void. Say intentions by one two four zero.",
		result.Transmission.Text)
	assert.False(t, at.IsZero())

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance, "the clearance is still what they were cleared to do")
	assert.True(t, state.Clearance.Void)
	assert.Equal(t, clearance.Squawk, state.Clearance.Squawk)
	assert.Equal(t, 23000, state.Clearance.AltitudeFt)
	assert.Equal(t, "CYYZ", state.Clearance.DestinationICAO)
}

// An aircraft that departed in time is told nothing and loses nothing.
func TestAnAircraftThatDepartedBeforeTheVoidTimeIsLeftAlone(t *testing.T) {
	h, _, _ := uncontrolled(t)
	issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, _ := voidTimer(t, h)

	// Reported as the time arrives, because a report ten minutes old would not
	// say where the aircraft is now.
	h.Advance(voidTimeWindow).World(seenAirborne(harnessClock.Add(voidTimeWindow)))
	result, err := h.TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_departed_before_the_void_time", result.NoActionReason)
	assert.False(t, deliveryState(t, h).Clearance.Void)
}

// A missing position report is not evidence that the aircraft departed, so the
// void time applies.
func TestAnAircraftNobodyCanSeeIsNotAssumedToHaveGone(t *testing.T) {
	h, _, _ := uncontrolled(t)
	issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, _ := voidTimer(t, h)

	h.World(contract.WorldView{})
	result, err := h.Advance(voidTimeWindow).TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.True(t, deliveryState(t, h).Clearance.Void)
}

// Asking again after the time has passed gets a new void time, not the old
// words repeated.
func TestAskingAgainAfterAVoidTimeGetsANewOne(t *testing.T) {
	h, model, _ := uncontrolled(t)
	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, _ := voidTimer(t, h)
	_, err := h.Advance(voidTimeWindow).TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	require.True(t, deliveryState(t, h).Clearance.Void)

	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
	})
	_, again := issuedClearance(t, h, "we are ready now, request our clearance again")

	assert.NotEqual(t, first.ID, again.ID, "a new release, not the old words")
	assert.False(t, again.Void)
	assert.True(t, again.VoidAt.After(first.VoidAt))
}

// A deadline set for a clearance that has since been reissued voids nothing.
// The new clearance has its own void time.
func TestAVoidTimerFromASupersededClearanceVoidsNothing(t *testing.T) {
	h, model, _ := uncontrolled(t)
	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	h.Advance(time.Minute)
	model.turns = append(model.turns, judgementStub{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "15000"},
	})
	_, amended := issuedClearance(t, h, "make it one five thousand")
	require.NotEqual(t, first.ID, amended.ID)

	result, err := h.TimerID(context.Background(), first.ID+":void", "delivery.clearance_void")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_void_timer_superseded", result.NoActionReason)
	assert.False(t, deliveryState(t, h).Clearance.Void)
}

// The clearance becomes void whether or not the pilot is still on the frequency
// to be told.
func TestAVoidTimeStillPassesForAPilotWhoHasRetuned(t *testing.T) {
	h, _, _ := uncontrolled(t)
	issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, _ := voidTimer(t, h)

	h.Tune(groundChannel)
	result, err := h.Advance(voidTimeWindow).TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.True(t, deliveryState(t, h).Clearance.Void)
}

// A VFR departure is only a code and a channel, so there is no permission for a
// void time to withdraw.
func TestAVFRDepartureGetsNoVoidTime(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "vfr_request", Confidence: 0.95}}}
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	text, clearance := issuedClearance(t, h, "VFR to the north, request squawk")
	assert.True(t, clearance.VoidAt.IsZero())
	assert.NotContains(t, text, "void")
}

// The board says the clearance is void and keeps everything else on it.
func TestTheBoardSaysAClearanceHasGoneVoid(t *testing.T) {
	h, _, record := uncontrolled(t)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	strip, held := record.standing(t)
	require.True(t, held)
	require.False(t, strip.Void)

	id, _ := voidTimer(t, h)
	_, err = h.Advance(voidTimeWindow).TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)

	strip, held = record.standing(t)
	require.True(t, held, "not taken off the board")
	assert.True(t, strip.Void)
	assert.Equal(t, "CYYZ", strip.DestinationICAO, "and still cleared to the same place")
	assert.Equal(t, 23000, strip.AltitudeFt)
}
