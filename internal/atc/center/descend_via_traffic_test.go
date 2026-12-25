package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A descend-via clearance needs separation all the way down, like any other
// level this position gives. Where the descent is not clear, the aircraft is
// stepped down as far as it is, and the arrival comes once it is clear (FAA JO
// 7110.65 4-5-7, 5-5-4).
func TestDescendViaIsNotIssuedIntoTraffic(t *testing.T) {
	due := eastOfBooth(66, 440)
	// Four miles ahead on the same track at FL300, where the descent goes.
	ahead := participant(due, "flight-2", 270, 4, 30000, 270, 440)
	h := intoVancouver(t, "08R", ahead)

	stepped := observed(t, h, ahead)
	require.NotNil(t, stepped)
	assert.NotContains(t, stepped.Text, "descend via")
	assert.Contains(t, stepped.Text, "descend and maintain flight level")
	state := centerState(t, h)
	require.NotNil(t, state.Assigned)
	assert.Greater(t, state.Assigned.AltitudeFt, 30000, "stopped above the traffic")
	assert.True(t, state.ViaSuspended, "the arrival waits for the descent to clear")
	assert.False(t, state.DescendVia)

	again := observed(t, h, ahead)
	if again != nil {
		assert.NotContains(t, again.Text, "descend", "one step, not one a report")
	}

	cleared := observed(t, h, eastOfBooth(60, 440))
	require.NotNil(t, cleared)
	assert.Equal(t, "TEST123, descend via the CANUC seven arrival, landing east.", cleared.Text)
	assert.True(t, centerState(t, h).DescendVia)
}

// An aircraft already at the level an alert gives it is told to maintain it,
// not to climb or descend to it.
func TestAnAlertKeepingTheAircraftWhereItIsSaysMaintain(t *testing.T) {
	book := newLevelBook()
	h := separating(t, book, requesting("30000"), judgementStub{Intent: "readback", Confidence: 0.95})
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three six zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request flight level three zero zero")
	require.NoError(t, err)
	require.Equal(t, 30000, centerState(t, h).Assigned.AltitudeFt)

	// Level at FL350, three miles ahead on the same track: the descent goes
	// through it.
	alert, err := h.World(participant(westbound(36000), "ahead", 270, 3, 35000, 270, 400)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	assert.Contains(t, alert.Transmission.Text, "traffic, twelve o'clock")
	assert.Contains(t, alert.Transmission.Text, ", maintain flight level three six zero.")
	assert.NotContains(t, alert.Transmission.Text, "descend and maintain flight level three six zero")
	assert.Equal(t, 36000, centerState(t, h).Assigned.AltitudeFt)
}

// An aircraft changing level is judged by where it is going, even with no level
// recorded for it. Taking it as level wherever it is seen would open a new
// encounter, with a different resolution, at each level it passes.
func TestAClimbingAircraftIsSeparatedFromWhereItIsGoing(t *testing.T) {
	book := newLevelBook()
	h := separating(t, book, judgementStub{Intent: "readback", Confidence: 0.95})
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three six zero")
	require.NoError(t, err)

	climbing := func(feet float64) contract.WorldView {
		view := participant(westbound(36000), "e75l", 90, 3, feet, 270, 400)
		view.Tracks[len(view.Tracks)-1].VerticalSpeedFpm = 2000
		return view
	}
	first, err := h.World(climbing(33100)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission, "a climb through the level is a loss")
	require.Contains(t, first.Transmission.Text, "climb and maintain")
	resolution := centerState(t, h).Assigned

	for _, feet := range []float64{34000, 34500, 35000} {
		next, err := h.World(climbing(feet)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if next.Transmission != nil {
			assert.NotContains(t, next.Transmission.Text, "traffic", "one instruction per encounter, at %v", feet)
		}
		assert.Equal(t, resolution, centerState(t, h).Assigned, "the resolution stands, at %v", feet)
	}
}

// Level traffic is judged at the level it is at.
func TestALevelAircraftIsNotTakenAsClimbing(t *testing.T) {
	book := newLevelBook()
	h := separating(t, book, judgementStub{Intent: "readback", Confidence: 0.95})
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three six zero")
	require.NoError(t, err)
	before := centerState(t, h).Assigned

	result, err := h.World(participant(westbound(36000), "level", 90, 3, 34000, 270, 400)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "maintain")
	}
	assert.Equal(t, before, centerState(t, h).Assigned, "nothing to separate it from")
}

// A reminder is for the level it was set for. The timer of a level since
// replaced must not remind the pilot of the current one, which has its own
// timer.
func TestTheClockOfAReplacedLevelRemindsNobody(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})
	_, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: centerState(t, h).Assigned.ID, Delivered: true})
	require.NoError(t, err)

	stale, err := h.Advance(readbackWindow).TimerID(context.Background(),
		contract.ReadbackTimerID("an-earlier-level"), "center.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission)
	assert.Equal(t, "center_reminder_for_a_replaced_level", stale.NoActionReason)
}
