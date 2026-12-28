package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// sentToGround is an aircraft across 25, stopped, and just told to contact Ground, and
// the transmission that said so.
func sentToGround(t *testing.T) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	h, _, _ := atTheLine(t)
	over := besideRunway25(185, -200)
	over.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: over})
	sent := reportAfter(t, h, 5*time.Second)
	require.NotNil(t, sent.Transmission)
	require.Contains(t, sent.Transmission.Text, "contact Ground")
	stopped := over
	stopped.GroundspeedKts = 0
	h.World(contract.WorldView{Ownship: stopped})
	return h, sent.Transmission
}

// SKW4651 crossed 13 at Moline, 25 December 2026, at minute 119.8, never heard
// "contact Ground", and stood on Tower's frequency for the rest of the flight.
func TestContactGroundIsSaidAgainWithNoWordOfIt(t *testing.T) {
	h, sent := sentToGround(t)
	assert.Nil(t, reportAfter(t, h, 3*time.Minute).Transmission, "it may still be in line")

	for range 2 {
		again := reportAfter(t, h, 4*time.Minute).Transmission
		require.NotNil(t, again)
		assert.Equal(t, sent.Text, again.Text)
		assert.Equal(t, sent.Elements, again.Elements)
		assert.False(t, again.StaleAt.IsZero(), "one said late would send it away from another runway")
		assert.False(t, again.OwedSince.IsZero(), "the first one's place in line")
		assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	}
	assert.Nil(t, reportAfter(t, h, time.Hour).Transmission, "twice, and no more")
}

func TestContactGroundThatWasNotPlayedIsSaidAgain(t *testing.T) {
	h, sent := sentToGround(t)
	delivered(t, h, sent.ID, false)
	again := reportAfter(t, h, 5*time.Second).Transmission
	require.NotNil(t, again)
	assert.Equal(t, sent.Text, again.Text)
	delivered(t, h, again.ID, true)
	assert.Nil(t, reportAfter(t, h, time.Hour).Transmission)
}

func TestContactGroundThatWasHeardIsNotSaidAgain(t *testing.T) {
	h, sent := sentToGround(t)
	delivered(t, h, sent.ID, true)
	assert.Nil(t, reportAfter(t, h, time.Hour).Transmission)
}

// The first can play after the second was decided.
func TestEitherContactGroundIsEnough(t *testing.T) {
	h, sent := sentToGround(t)
	again := reportAfter(t, h, 4*time.Minute).Transmission
	require.NotNil(t, again)
	delivered(t, h, sent.ID, true)
	delivered(t, h, again.ID, false)
	assert.Nil(t, reportAfter(t, h, time.Hour).Transmission)
}

// One the channel was too busy for was never said, and does not count.
func TestContactGroundDroppedInLineIsStillOwed(t *testing.T) {
	h, sent := sentToGround(t)
	delivered(t, h, sent.ID, false)
	for range 5 {
		again := reportAfter(t, h, 5*time.Second).Transmission
		require.NotNil(t, again)
		_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: again.ID, Reason: contract.DeliveryStale})
		require.NoError(t, err)
	}
}

// Sent here again for another runway, it is this position's, and is not sent away.
func TestContactGroundIsForgottenWhenTheAircraftComesBack(t *testing.T) {
	h, _ := sentToGround(t)
	_, err := h.Coordination(t.Context(), givenToDepart("25"))
	require.NoError(t, err)
	again := reportAfter(t, h, 5*time.Minute).Transmission
	if again != nil {
		assert.NotContains(t, again.Text, "contact Ground")
	}
}
