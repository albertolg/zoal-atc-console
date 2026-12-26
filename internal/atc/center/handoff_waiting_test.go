package center_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// handedAndWaiting is an arrival told to contact its approach, with the call still
// in line for the channel.
func handedAndWaiting(t *testing.T) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	first := handedToApproach(t, h).Transmission
	require.Contains(t, first.Text, "contact Toronto Terminal")
	return h, first
}

func reportAfter(t *testing.T, h *scenario.Harness, after time.Duration) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(after).World(near(34, 14000)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result
}

func handoffResult(t *testing.T, h *scenario.Harness, id string, played bool) {
	t.Helper()
	settled, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Delivered: played})
	require.NoError(t, err)
	assert.Nil(t, settled.Transmission)
}

// ENY3549, simulated O'Hare, 25 December 2026: handed on at minute 92.1, told again at
// 93.2 and 94.2, and all three were still in line at 127 (C110).
func TestAHandoffStillInLineIsNotSaidAgain(t *testing.T) {
	h, first := handedAndWaiting(t)
	for range 3 {
		assert.Nil(t, reportAfter(t, h, time.Minute).Transmission)
	}
	assert.Zero(t, centerState(t, h).HandoffRepeats)

	handoffResult(t, h, first.ID, true)
	assert.Nil(t, reportAfter(t, h, 50*time.Second).Transmission, "a minute from hearing it")
	again := reportAfter(t, h, 10*time.Second).Transmission
	require.NotNil(t, again)
	assert.Equal(t, first.Text, again.Text)

	assert.Nil(t, reportAfter(t, h, time.Minute).Transmission, "the repeat is in line too")
	handoffResult(t, h, again.ID, true)
	last := reportAfter(t, h, time.Minute).Transmission
	require.NotNil(t, last)
	handoffResult(t, h, last.ID, true)
	assert.Nil(t, reportAfter(t, h, time.Minute).Transmission, "twice, and no more")
}

func TestAHandoffThatDidNotPlayIsSaidAgainAtOnce(t *testing.T) {
	h, first := handedAndWaiting(t)
	handoffResult(t, h, first.ID, false)
	again := reportAfter(t, h, 5*time.Second).Transmission
	require.NotNil(t, again)
	assert.Equal(t, first.Text, again.Text)
}

func TestAHandoffNothingIsHeardOfIsSaidAgain(t *testing.T) {
	h, first := handedAndWaiting(t)
	again := reportAfter(t, h, 4*time.Minute).Transmission
	require.NotNil(t, again)
	assert.Equal(t, first.Text, again.Text)
}

// The next position tells this one that the pilot has not called. The pilot has not
// been told to yet.
func TestACentreToldThePilotNeverCalledWaitsForItsOwnHandoff(t *testing.T) {
	h, first := handedAndWaiting(t)
	noContact := func(after time.Duration) atcruntime.Result {
		told, err := h.Advance(after).Coordination(t.Context(), contract.CoordinationEvent{
			Kind: "center.no_contact", From: contract.RoleCenter, To: contract.RoleCenter, FromStation: "CYYZ_APP",
			Payload: []byte(`{"fromStation":"CYYZ_APP"}`),
		})
		require.NoError(t, err)
		return told
	}
	waiting := noContact(2 * time.Minute)
	assert.Nil(t, waiting.Transmission)
	assert.Equal(t, "center_no_contact_handoff_not_said_yet", waiting.NoActionReason)

	handoffResult(t, h, first.ID, true)
	told := noContact(2 * time.Minute)
	require.NotNil(t, told.Transmission)
	assert.Equal(t, first.Text, told.Transmission.Text)
}
