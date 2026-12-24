package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into San Diego UAL2177 was cleared to descend via the COMIX2 with an E75L
// five miles away below it, and thirteen seconds later it was a safety alert
// (#1266). The published descent is a level this position gives like any
// other: where it is not separated, the aircraft is stepped down as far as it
// is, and the arrival comes when the descent is clear (FAA JO 7110.65 4-5-7,
// 5-5-4).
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

// The resolution for UAL2177 at FL350 was "descend and maintain flight level
// three five zero": the aircraft's own level, said as a descent (#1266). An
// aircraft already at the level it is to keep is told to maintain it.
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

// An E75L climbing through FL331 with nobody's level recorded for it was taken
// as level there, so the alert kept UAL2177 at FL350; at FL340 the encounter
// was over, and just above it the alert climbed UAL2177 to FL370 (#1266). An
// aircraft changing level is read by where it is going, so the encounter is
// seen once and resolved one way.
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

// A level recorded for the traffic that lies the way it is moving stands; a
// level aircraft is where it is.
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

// A reminder is for the level it was set for. The clock of a level since
// replaced reminded the pilot of the level standing now, on top of that
// level's own clock (#1266).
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
