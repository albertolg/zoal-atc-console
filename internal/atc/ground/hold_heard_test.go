package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// reports is the aircraft's next position report, two seconds on.
func reports(t *testing.T, h *scenario.Harness, world contract.WorldView) atcruntime.Result {
	t.Helper()
	h.Advance(2 * time.Second)
	result, err := h.World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result
}

// alone is along with nobody ahead.
func alone(t *testing.T) contract.WorldView {
	world := along(t, 80, true)
	world.Tracks = nil
	return world
}

// At a simulated O'Hare AAL463 was told to hold, continue, hold and continue
// within eight seconds, and heard all four seven minutes later. Until the hold
// is heard nothing more is said, and then it is sent on once, in the place in
// line it has been owed since the way last cleared.
func TestAHoldWaitingToBeSaidIsFollowedByOneContinue(t *testing.T) {
	h := taxiing(t)
	hold := toldToHold(t, h)
	var cleared time.Time
	for range 3 {
		require.Nil(t, reports(t, h, alone(t)).Transmission)
		cleared = groundState(t, h).ClearSince
		require.False(t, cleared.IsZero())
		require.Nil(t, reports(t, h, along(t, 80, true)).Transmission)
		require.True(t, groundState(t, h).ClearSince.IsZero())
	}
	require.Nil(t, reports(t, h, alone(t)).Transmission)
	last := groundState(t, h).ClearSince
	require.True(t, last.After(cleared))
	h.Advance(2 * time.Minute)
	require.Nil(t, reports(t, h, alone(t)).Transmission, "still in line, for all Ground knows")

	heard(t, h, hold)
	going := reports(t, h, alone(t))
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
	assert.Equal(t, last, going.Transmission.OwedSince)

	heard(t, h, hold) // told twice
	assert.Nil(t, reports(t, h, alone(t)).Transmission, "sent on once")
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

// A second reason to stop, while the hold for the first is still in line, needs
// no words: the pilot is about to be told to hold, and is not sent on until the
// second has gone too.
func TestAHoldWaitingToBeSaidStandsForTheNextAircraftAhead(t *testing.T) {
	h := taxiing(t)
	hold := toldToHold(t, h)
	require.Nil(t, reports(t, h, alone(t)).Transmission)

	next := along(t, 90, true)
	next.Tracks[0].ID, next.Tracks[0].AircraftType = "ac77", "B738"
	require.Nil(t, reports(t, h, next).Transmission)
	assert.Equal(t, "ac77", groundState(t, h).SpacingHeld, "held for the one that is there now")

	heard(t, h, hold)
	next.Ownship.GroundspeedKts = 0
	require.Nil(t, reports(t, h, next).Transmission, "the second is still there")
	going := clearForLongEnough(t, h, alone(t))
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
}

// A hold the pilot never heard stops nobody, so an aircraft still closing on
// the traffic is told again at once, and one whose way has cleared is sent on
// once, in case it did hear.
func TestAHoldThatWasNotHeard(t *testing.T) {
	unheard := func(t *testing.T) *scenario.Harness {
		h := taxiing(t)
		_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: toldToHold(t, h), Reason: "no_answer"})
		require.NoError(t, err)
		return h
	}
	t.Run("still closing", func(t *testing.T) {
		h := unheard(t)
		again := reports(t, h, along(t, 70, true))
		require.NotNil(t, again.Transmission)
		assert.Equal(t, "TEST123, hold position, A339 ahead.", again.Transmission.Text)
		assert.Nil(t, reports(t, h, along(t, 60, true)).Transmission, "that one is on its way")
	})
	t.Run("clear", func(t *testing.T) {
		h := unheard(t)
		going := clearForLongEnough(t, h, alone(t))
		require.NotNil(t, going.Transmission)
		assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
		assert.Nil(t, reports(t, h, alone(t)).Transmission)
	})
}

// Words that would stop the aircraft in the wrong place are not said. Nothing is owed for
// them where the way has cleared, and an aircraft still closing is told again, in the place
// in line the first words had.
func TestAHoldThatCameTooLateIsDropped(t *testing.T) {
	late := func(t *testing.T) (*scenario.Harness, *contract.Transmission) {
		h := taxiing(t)
		first := reports(t, h, along(t, 80, true)).Transmission
		require.NotNil(t, first)
		assert.False(t, first.Separates, "in line behind another, the pilot sees it")
		assert.WithinDuration(t, first.StaleAt, scenarioNow, time.Minute)
		word(t, h, first.ID, false)
		return h, first
	}
	t.Run("clear", func(t *testing.T) {
		h, _ := late(t)
		assert.Nil(t, clearForLongEnough(t, h, alone(t)).Transmission)
		assert.Empty(t, groundState(t, h).SpacingHeld)
	})
	t.Run("still closing", func(t *testing.T) {
		h, _ := late(t)
		again := reports(t, h, along(t, 70, true)).Transmission
		require.NotNil(t, again)
		assert.False(t, again.OwedSince.IsZero())
		assert.True(t, again.OwedSince.Before(again.StaleAt))
		heard(t, h, again.ID)
		assert.Zero(t, groundState(t, h).HoldOwed)
	})
	t.Run("for one standing still", func(t *testing.T) {
		h := taxiing(t)
		view := along(t, 80, true)
		view.Tracks[0].Motion = contract.MotionStopped
		said := reports(t, h, view).Transmission
		require.NotNil(t, said)
		assert.Zero(t, said.StaleAt, "it is there however late the words are")
	})
}

// Word of a hold can be lost. After four minutes the aircraft is sent on, or
// stopped again, without it. Word that comes after that changes nothing.
func TestAHoldNobodyReportsOnIsNotWaitedForForever(t *testing.T) {
	t.Run("clear", func(t *testing.T) {
		h := taxiing(t)
		hold := toldToHold(t, h)
		require.Nil(t, reports(t, h, alone(t)).Transmission)
		since := groundState(t, h).ClearSince
		h.Advance(4 * time.Minute)
		going := reports(t, h, alone(t))
		require.NotNil(t, going.Transmission)
		assert.Equal(t, "TEST123, continue taxi, hold short of runway one four.", going.Transmission.Text)
		assert.Equal(t, since, going.Transmission.OwedSince, "behind the hold, if that is still in line")

		heard(t, h, hold)
		assert.Nil(t, reports(t, h, alone(t)).Transmission)
		assert.Empty(t, groundState(t, h).SpacingHeld)
	})
	t.Run("still closing", func(t *testing.T) {
		h := taxiing(t)
		first := toldToHold(t, h)
		h.Advance(4 * time.Minute)
		again := reports(t, h, along(t, 70, true))
		require.NotNil(t, again.Transmission)
		assert.Equal(t, "TEST123, hold position, A339 ahead.", again.Transmission.Text)

		heard(t, h, first)
		require.Nil(t, reports(t, h, alone(t)).Transmission, "the second is still in line")
		heard(t, h, again.Transmission.ID)
		assert.NotNil(t, clearForLongEnough(t, h, alone(t)).Transmission)
	})
}

// Holding short of a runway waits for nothing: the alert goes out while a hold
// behind traffic is still in line.
func TestARunwayAlertDoesNotWaitForAHoldToBeHeard(t *testing.T) {
	h := taxiing(t)
	toldToHold(t, h)
	require.Nil(t, reports(t, h, alone(t)).Transmission)
	require.NotEmpty(t, groundState(t, h).Taxi.HoldShort)

	alert := reports(t, h, between("hold14", "a3", 0.5))
	require.NotNil(t, alert.Transmission)
	assert.Equal(t, contract.CategorySafetyAlert, alert.Transmission.Category)
	assert.Contains(t, alert.Transmission.Text, "hold position")
}

// A pilot who reads the hold back wrong is told it again. The "continue taxi"
// they are owed is said after that and not before, or they would hold for good.
func TestAContinueIsSaidAfterAHoldRepeatedMeanwhile(t *testing.T) {
	model := &speaking{readback: readBackWrongly("instruction", "hold position", "taxi"), turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.92, Slots: map[string]string{}},
	}}
	h := complexGroundHolding(t, model, newAuthority())
	h.World(at("gate12"))
	_, err := h.Pilot(t.Context(), "taxi runway two five")
	require.NoError(t, err)
	hold := toldToHold(t, h)
	require.Nil(t, reports(t, h, alone(t)).Transmission)
	before := groundState(t, h).ClearSince
	h.Advance(5 * time.Second)
	again, err := h.Pilot(t.Context(), "taxi runway two five, test one two three")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	require.Contains(t, again.Transmission.Text, "negative. hold position")

	heard(t, h, hold)
	h.Advance(2 * time.Second)
	going := clearForLongEnough(t, h, alone(t))
	require.NotNil(t, going.Transmission)
	assert.True(t, going.Transmission.OwedSince.After(before.Add(5*time.Second)))
}

// An arrival giving way has given its pavement back. When the lane clears before
// it has heard the hold it is still rolling, so the pavement is taken again at
// once and only the words wait.
func TestAnArrivalThatHasNotHeardTheHoldTakesItsPavementBack(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}), zones)
	h.World(onRamp("sw", "w", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to gate one")
	require.NoError(t, err)

	const lane = "segment:R_L1|R_W"
	pushed := rampAircraft("jza780", "CRJ7", "l1", "l1", 0, scenarioNow)
	held := reports(t, h, onRamp("w", "l1", 12, pushed))
	require.NotNil(t, held.Transmission)
	require.NotContains(t, zones.placesAt("RAMP", "flight-1"), lane)

	require.Nil(t, reports(t, h, onRamp("w", "l1", 12)).Transmission)
	assert.Contains(t, zones.placesAt("RAMP", "flight-1"), lane)

	require.Nil(t, reports(t, h, onRamp("w", "l1", 12, pushed)).Transmission)
	assert.NotContains(t, zones.placesAt("RAMP", "flight-1"), lane, "and given back for the next one out")

	require.Nil(t, reports(t, h, onRamp("w", "l1", 12)).Transmission)
	heard(t, h, held.Transmission.ID)
	going := clearForLongEnough(t, h, onRamp("w", "l1", 0))
	require.NotNil(t, going.Transmission)
	assert.Equal(t, "TEST123, continue taxi.", going.Transmission.Text)
	assert.Empty(t, groundState(t, h).RampHeld)
}
