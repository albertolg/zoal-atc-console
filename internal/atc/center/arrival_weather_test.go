package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// headOn is the aircraft 66 miles before BOOTH descending via CANUC7, with an
// eastbound A320 eight miles ahead at flight level three seven zero, in the
// middle of the arrival's published descent.
func headOn() contract.WorldView {
	world := eastOfBooth(66, 440)
	return participant(world, "flight-2", 270, 8, 37000, 90, 440)
}

// alertedOnTheArrival is an arrival cleared to descend via CANUC7, then given a
// level that stops it short of traffic in the descent.
func alertedOnTheArrival(t *testing.T, model *speaking) *scenario.Harness {
	t.Helper()
	h := intoVancouverHearing(t, model, "08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, eastOfBooth(66, 440))
	cleared := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, cleared)
	require.Contains(t, cleared.Text, "descend via the CANUC seven arrival")
	alert := observed(t, h, headOn())
	require.NotNil(t, alert)
	require.Contains(t, alert.Text, "traffic, twelve o'clock")
	require.NotContains(t, alert.Text, "immediately", "kept apart, not alerted")
	require.Contains(t, alert.Text, "descend and maintain flight level three eight zero")
	state := centerState(t, h)
	require.False(t, state.DescendVia, "an assigned altitude suspends the arrival's")
	require.True(t, state.ViaSuspended)
	return h
}

// An assigned altitude suspends a descend-via clearance until it is issued
// again (FAA JO 7110.65 4-5-7, AIM 5-4-1), so the arrival is issued again as
// soon as the descent is clear.
func TestTheArrivalIsGivenBackOnceTheTrafficHasPassed(t *testing.T) {
	h := alertedOnTheArrival(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}})

	still := observed(t, h, headOn())
	if still != nil {
		assert.NotContains(t, still.Text, "descend via", "the traffic is still in the descent")
	}

	// Not on the next report: the stop stands for a minute first.
	assert.Nil(t, observed(t, h, eastOfBooth(63, 440)))
	h.Advance(time.Minute)
	cleared := observed(t, h, eastOfBooth(60, 440))
	require.NotNil(t, cleared)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", cleared.Text)
	assert.True(t, cleared.RequiresReadback)
	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.False(t, state.ViaSuspended)
	assert.Nil(t, state.Assigned, "the arrival's altitudes replace the alert's")
}

// Asked for lower while the traffic is still in the way, the pilot hears why
// and what to keep doing.
func TestARequestForLowerWhileStoppedForTrafficIsToldWhy(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "altitude_request", Confidence: 0.92, Slots: map[string]string{"direction": "lower"}},
	}}
	h := alertedOnTheArrival(t, model)
	h.World(headOn())

	heard, err := h.Pilot(context.Background(), "request descend via the arrival")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, unable lower due traffic, maintain flight level three eight zero.", heard.Transmission.Text)
}

// A wrong readback of the alert's level, once the traffic has gone, is answered
// with the arrival rather than with the level again.
func TestAWrongReadbackOfTheAlertLevelOnceClearGetsTheArrivalBack(t *testing.T) {
	model := &speaking{
		turns:    []judgementStub{{Intent: "check_in", Confidence: 0.95}, {Intent: "readback", Confidence: 0.9}},
		readback: readBackWrongly("altitude", "38000", "via arrival"),
	}
	h := alertedOnTheArrival(t, model)
	h.World(eastOfBooth(60, 440))

	heard, err := h.Pilot(context.Background(), "descend via arrival, test one two three")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", heard.Transmission.Text)
}

// "Stand by" from the pilot asks the frequency to wait, so it gets no reply.
func TestAPilotStandingByIsNotAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "standing_by", Confidence: 0.93},
	}}
	h := alertedOnTheArrival(t, model)

	heard, err := h.Pilot(context.Background(), "standby, test one two three")
	require.NoError(t, err)
	assert.Nil(t, heard.Transmission)
	assert.Equal(t, "center_pilot_standing_by", heard.NoActionReason)
}

// weatherAhead is an arrival on CANUC7 whose pilot's next call is a weather
// deviation request with the given slots.
func weatherAhead(t *testing.T, slots map[string]string) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "weather_deviation", Confidence: 0.93, Slots: slots},
	}}
	return intoVancouverHearing(t, model, "08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, eastOfBooth(140, 440))
}

// The pilot sees the weather and the controller sees the traffic. A deviation
// is approved together with where to rejoin (FAA JO 7110.65 2-6-4).
func TestADeviationAroundWeatherIsApprovedWithWhereToRejoin(t *testing.T) {
	h := weatherAhead(t, map[string]string{})
	h.World(eastOfBooth(140, 440))

	heard, err := h.Pilot(context.Background(), "request vectors around the weather ahead")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, deviations left and right of course approved, when able proceed direct BOOTH.",
		heard.Transmission.Text)
	assert.True(t, heard.Transmission.RequiresReadback)
}

// A side with traffic on it is not approved. A pilot who names no side gets the
// clear one.
func TestADeviationIsApprovedOnlyToTheSideClearOfTraffic(t *testing.T) {
	h := weatherAhead(t, map[string]string{})
	// Westbound: traffic nine miles off the right side (north), at the same
	// level.
	h.World(participant(eastOfBooth(140, 440), "flight-2", 330, 9, 38800, 270, 440))

	heard, err := h.Pilot(context.Background(), "request deviation for weather")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Contains(t, heard.Transmission.Text, "deviation left of course approved")
}

// A request for the side the traffic is on is refused with the reason (FAA JO
// 7110.65 2-6-4 c).
func TestADeviationTowardTrafficIsRefusedWithTheReason(t *testing.T) {
	h := weatherAhead(t, map[string]string{"direction": "right"})
	h.World(participant(eastOfBooth(140, 440), "flight-2", 330, 9, 38800, 270, 440))

	heard, err := h.Pilot(context.Background(), "request deviation right for weather")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, unable deviation right due traffic, two o'clock, niner miles, "+
		"flight level three eight eight, A339, advise if able deviation left.", heard.Transmission.Text)
}

// The alert's level stands while the traffic is a factor, so the planned
// descent must not take the aircraft down through it.
func TestNoPlannedDescentUndoesASafetyAlertsLevel(t *testing.T) {
	h := alertedOnTheArrival(t, &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}})
	for range 3 {
		said := observed(t, h, headOn())
		if said != nil {
			assert.NotContains(t, said.Text, "descend and maintain", "nothing gives another level through the traffic")
			assert.NotContains(t, said.Text, "cross ")
		}
	}
	state := centerState(t, h)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 38000, state.Assigned.AltitudeFt, "the alert's level is still the one standing")
}
