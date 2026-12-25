package approach_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// DAL1147 at a simulated O'Hare called late, abeam the field at 18,000 feet and
// flying past it. It reported the field, was cleared for the visual, and flew on
// for 16 miles, because the clearance had ended the vectors.
func TestNoVisualIsClearedToAnAircraftFlyingPastTheField(t *testing.T) {
	for name, start := range map[string]contract.WorldView{
		"too high abeam the field": relativeTo(1.4, 7.6, trueCourse08R, 18000),
		"past it and going away":   relativeTo(-12, 1.5, trueCourse08R, 4000),
	} {
		t.Run(name, func(t *testing.T) {
			h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
				{Intent: "check_in", Confidence: 0.95},
				{Intent: "field_in_sight", Confidence: 0.95},
			}}, start)
			pilotSays(t, h, "approach, test one two three with you")
			require.NoError(t, h.Played(t.Context()))

			assert.NotContains(t, pilotSays(t, h, "field in sight"), "cleared visual approach")
			assert.True(t, approachState(t, h).FieldInSight, "the report is kept")
			require.NoError(t, h.Played(t.Context()))

			result, err := h.Advance(3*time.Minute).World(start).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission, "it is brought round: %s", result.NoActionReason)
			assert.Contains(t, result.Transmission.Text, "heading")
			assert.NotContains(t, result.Transmission.Text, "cleared visual approach")
		})
	}
}

// On a downwind beside the field at a height it can lose, the visual is cleared
// at once: the pilot turns in when they like.
func TestAVisualIsClearedOnTheDownwind(t *testing.T) {
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, relativeTo(5, 4, trueCourse08R+180, 3000))
	pilotSays(t, h, "approach, test one two three with you")
	assert.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach runway zero eight right")
}

// A visual that was never heard is not said again once the aircraft has flown
// past the field: it is brought round instead.
func TestALostVisualIsNotSaidAgainPastTheField(t *testing.T) {
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, relativeTo(9, 3, trueCourse08R, 3000))
	pilotSays(t, h, "approach, test one two three with you")
	require.NoError(t, h.Played(t.Context()))
	require.Contains(t, pilotSays(t, h, "field in sight"), "cleared visual approach")
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{
		TransmissionID: approachState(t, h).Approach.ID, Reason: "aircraft_not_listening_on_frequency",
	})
	require.NoError(t, err)

	result, err := h.Advance(3*time.Minute).World(relativeTo(-12, 1.5, trueCourse08R, 4000)).
		WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "heading")
	assert.NotContains(t, result.Transmission.Text, "cleared visual approach")
}

// On its base the runway can be a little behind the wing. The turn onto final
// points the aircraft at it, so the visual still comes with that turn.
func TestTheVisualComesWithTheTurnFromABaseLeadingAway(t *testing.T) {
	h := atAUSFieldWithWake(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}, relativeTo(4, 5, trueCourse08R+180, 4000))
	pilotSays(t, h, "approach, test one two three with you")
	require.NoError(t, h.Played(t.Context()))
	var said []string
	sighted := false
	for _, at := range []contract.WorldView{
		relativeTo(6, 5, trueCourse08R+180, 4000), relativeTo(10, 5, trueCourse08R+180, 4000),
		relativeTo(14, 5, trueCourse08R+180, 4000), relativeTo(15, 4, trueCourse08R+115, 4000),
		relativeTo(15, 3, trueCourse08R+115, 4000), relativeTo(15, 2, trueCourse08R+115, 4000),
	} {
		result, err := h.Advance(flown).World(at).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			said = append(said, result.Transmission.Text)
			require.NoError(t, h.Played(t.Context()))
		}
		if approachState(t, h).Vectoring != nil && !sighted {
			sighted = true
			said = append(said, pilotSays(t, h, "field in sight"))
			require.NoError(t, h.Played(t.Context()))
		}
	}
	require.True(t, sighted, "%q", said)
	all := strings.Join(said, " | ")
	assert.Contains(t, all, "cleared visual approach runway zero eight right")
	assert.NotContains(t, all, "cleared ILS")
}
