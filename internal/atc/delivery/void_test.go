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

// The clearance that stops being one at a stated time.
//
// A towered field releases its own departures and the clearance stands until
// somebody says otherwise. A field with no tower has nobody to do that, so the
// clearance carries its own limit — and when the limit passes it withdraws
// permission to leave, not the route, the level or the code.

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

// voidAt is the deadline the controller set for a clearance.
func voidTimer(t *testing.T, h *scenario.Harness) (string, time.Time) {
	t.Helper()
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	require.False(t, state.Clearance.VoidAt.IsZero(), "no void time was issued")
	return state.Clearance.ID + ":void", state.Clearance.VoidAt
}

// A field with nobody to release its departures gives the pilot the limit
// itself, in both halves: when the clearance stops being one, and by when to
// say what they are doing if they are still on the ground.
func TestAFieldWithNoTowerIssuesAVoidTime(t *testing.T) {
	h, _, _ := uncontrolled(t)

	text, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.False(t, clearance.VoidAt.IsZero())
	assert.Contains(t, text, "clearance void if not off by one two one zero")
	assert.Contains(t, text, "advise not later than one two four zero of intentions")
}

// A field with a tower has somebody to put the aircraft on the runway, and a
// clearance that stands until they say otherwise.
func TestAToweredFieldIssuesNoVoidTime(t *testing.T) {
	h, _, _ := readingBack(t)

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.VoidAt.IsZero())
	assert.NotContains(t, state.Clearance.Text, "void")
}

// The time arrives with the aircraft still on the ground. What it takes away is
// permission to leave — a controller that modelled this by deleting the
// clearance would have thrown away the route, the level and the code, all of
// which still stand.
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

// They went, which is what the time was for. Nothing is said and nothing is
// withdrawn.
func TestAnAircraftThatDepartedBeforeTheVoidTimeIsLeftAlone(t *testing.T) {
	h, _, _ := uncontrolled(t)
	issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	id, _ := voidTimer(t, h)

	// Reported as the time arrives, not ten minutes before it: a position that
	// old says where they were, and the controller is asking where they are.
	h.Advance(voidTimeWindow).World(seenAirborne(harnessClock.Add(voidTimeWindow)))
	result, err := h.TimerID(context.Background(), id, "delivery.clearance_void")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "delivery_departed_before_the_void_time", result.NoActionReason)
	assert.False(t, deliveryState(t, h).Clearance.Void)
}

// A report this console does not have is not evidence that anybody departed.
// The void time is the safe thing to apply.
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

// Asking again after the time has passed is asking for a release, not for the
// same words with a time in them that is already gone.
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

// A deadline set for a clearance that has since been reissued. The one in force
// has a void time of its own and has not reached it.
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

// A time passing is not something the pilot has to hear for it to have passed.
// The clearance is void either way; there is simply nobody listening here.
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

// A VFR departure is a code and a channel and nothing that authorizes leaving
// the ground, so there is no permission for a void time to withdraw.
func TestAVFRDepartureGetsNoVoidTime(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "vfr_request", Confidence: 0.95}}}
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	text, clearance := issuedClearance(t, h, "VFR to the north, request squawk")
	assert.True(t, clearance.VoidAt.IsZero())
	assert.NotContains(t, text, "void")
}

// The board says the clearance is void and keeps everything else on it. A
// position reading it is looking at an aircraft that is not departing on it.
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
