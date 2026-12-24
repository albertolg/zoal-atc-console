package approach_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Minneapolis on 24 November BSC24 was told "vector for visual approach
// runway one seven", never reported the field, and was next told "cleared
// localizer runway one seven approach" with nothing between (A61). Vectored
// for the visual, the pilot is shown where the field is (FAA JO 7110.65
// 7-4-3), and still without it at the base is told the approach to expect has
// changed (4-7-10) before being cleared for it.
func TestAPilotWhoNeverSeesTheFieldIsShownItThenToldOfTheChange(t *testing.T) {
	for _, start := range []contract.WorldView{
		// Vectors that begin on a base: the change is said on its own.
		relativeTo(14, 9, trueCourse08R+180, 4000),
		// A downwind: the change goes with the base turn.
		relativeTo(-10, 6, trueCourse08R, 5000),
	} {
		start.Ownship.GroundspeedKts = 210
		h := atAUSField(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}, start)
		require.Contains(t, pilotSays(t, h, "approach, test one two three with you"), "Expect visual approach")

		said := flyVectors(t, h, start, 14)
		require.NotEmpty(t, said)
		require.Contains(t, said[0], "vector for visual approach runway zero eight right", "%q", said)

		pointed, expected := -1, -1
		for index, line := range said {
			if strings.Contains(line, "o'clock") && strings.Contains(line, "report it in sight") {
				pointed = index
			}
			if strings.Contains(line, "expect ILS runway zero eight right approach") && expected < 0 {
				expected = index
			}
		}
		require.GreaterOrEqual(t, pointed, 0, "the field was never pointed out: %q", said)
		require.GreaterOrEqual(t, expected, 0, "the change of approach was never said: %q", said)
		assert.Less(t, pointed, expected, "%q", said)
		assert.Contains(t, said[len(said)-1], "cleared ILS runway zero eight right approach", "%q", said)
		assert.Less(t, expected, len(said)-1, "the change was said before the clearance, not with it: %q", said)
	}
}

// The pilot who reports the field on the way in is cleared for the visual,
// and pointed out to nobody.
func TestAPilotWhoReportsTheFieldIsNotPointedAtIt(t *testing.T) {
	start := relativeTo(14, 9, trueCourse08R+180, 4000)
	start.Ownship.GroundspeedKts = 210
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")

	text := pilotSays(t, h, "field in sight")

	assert.Contains(t, text, "cleared visual approach runway zero eight right")
	assert.NotContains(t, text, "o'clock")
}

// Into Minneapolis "cleared visual approach runway one seven" was never sent:
// the telemetry had stopped, and the console would not speak to a pilot it had
// not heard from. The pilot still has the field, so the clearance is still
// theirs, and it is said again once they can hear it (A61).
func TestAVisualClearanceThatNeverReachedTheCockpitIsSaidAgain(t *testing.T) {
	start := relativeTo(9, 3, trueCourse08R, 3000)
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")
	require.NoError(t, h.Played(context.Background()))
	require.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach")
	first := approachState(t, h).Approach.ID

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: first, Reason: "aircraft_not_listening_on_frequency",
	})
	require.NoError(t, err)
	require.Nil(t, approachState(t, h).Approach, "a clearance never heard is no clearance")

	again, err := h.Advance(3*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission, "the clearance was never said again")
	assert.Contains(t, again.Transmission.Text, "cleared visual approach runway zero eight right")
	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.NotEqual(t, first, state.Approach.ID)
	assert.Equal(t, uint8(1), state.Resaid)
}

// Said again only so often: a radio that never plays does not get the
// clearance every few seconds for ever.
func TestAVisualClearanceIsSaidAgainOnlyTwice(t *testing.T) {
	start := relativeTo(9, 3, trueCourse08R, 3000)
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")
	require.NoError(t, h.Played(context.Background()))
	pilotSays(t, h, "field in sight")

	resaid := 0
	for range 5 {
		if approach := approachState(t, h).Approach; approach != nil {
			_, err := h.Delivery(context.Background(), contract.DeliveryResult{
				TransmissionID: approach.ID, Reason: "aircraft_not_listening_on_frequency",
			})
			require.NoError(t, err)
		}
		result, err := h.Advance(3*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && strings.Contains(result.Transmission.Text, "cleared visual approach") {
			resaid++
		}
	}
	assert.Equal(t, 2, resaid)
}

// A clearance the cockpit never says a word about — no "played", no "could
// not play" — was never heard either. Into Minneapolis the reminder re-armed
// every twenty seconds until the aircraft had landed.
func TestAClearanceNothingIsEverHeardAboutIsTakenBack(t *testing.T) {
	start := relativeTo(9, 3, trueCourse08R, 3000)
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, start)
	pilotSays(t, h, "approach, test one two three with you")
	require.NoError(t, h.Played(context.Background()))
	pilotSays(t, h, "field in sight")
	first := approachState(t, h).Approach.ID

	result, err := h.Advance(20*time.Second).TimerID(context.Background(), first+":readback", "approach.readback_overdue")
	require.NoError(t, err)
	assert.Equal(t, "approach_clearance_not_yet_heard", result.Outcome.NoActionReason)
	require.NotNil(t, approachState(t, h).Approach, "twenty seconds is the voice, not a lost clearance")

	result, err = h.Advance(45*time.Second).TimerID(context.Background(), first+":readback", "approach.readback_overdue")
	require.NoError(t, err)
	assert.Equal(t, "approach_clearance_never_heard", result.Outcome.NoActionReason)
	assert.Nil(t, approachState(t, h).Approach)

	again, err := h.Advance(3*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cleared visual approach runway zero eight right")
}
