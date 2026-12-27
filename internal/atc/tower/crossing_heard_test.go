package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// unheardAtTheLine is an aircraft cleared across 25 from its hold line, with nothing
// said about whether it heard that, and the transmission.
func unheardAtTheLine(t *testing.T) (*scenario.Harness, *authority, string) {
	t.Helper()
	h, runways, said := crossing25(t, besideRunway25(185, 130))
	require.Contains(t, said, "cross runway two five")
	return h, runways, towerState(t, h).Crossing.Issued
}

// unsaid is the result of a transmission that was out of date before its channel was free.
func unsaid(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Reason: contract.DeliveryStale})
	require.NoError(t, err)
}

// stopped reports the aircraft every 10 seconds, with the runway kept for it, until
// something is said, and is how long that took.
func stopped(t *testing.T, h *scenario.Harness, runways *authority, atMost time.Duration) (*contract.Transmission, time.Duration) {
	t.Helper()
	var after time.Duration
	for after < atMost {
		after += 10 * time.Second
		result := reportAfter(t, h, 10*time.Second)
		require.True(t, held25(runways), "after %s", after)
		if result.Transmission != nil {
			return result.Transmission, after
		}
	}
	return nil, after
}

// SKW5402 stood at the line for 28R while its crossing waited for the channel. It was
// cancelled as "not started" and the pilot had never been told to cross. The time to go
// counts from when the pilot heard.
func TestTheTimeToCrossCountsFromHearingIt(t *testing.T) {
	for _, late := range []time.Duration{5 * time.Second, 100 * time.Second, 150 * time.Second} {
		t.Run(late.String(), func(t *testing.T) {
			h, runways, id := unheardAtTheLine(t)
			for range late / (5 * time.Second) {
				require.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
				require.True(t, held25(runways))
			}
			delivered(t, h, id, true)
			said, after := stopped(t, h, runways, 5*time.Minute)
			require.NotNil(t, said)
			assert.Equal(t, crossingCancelled, said.Text)
			assert.GreaterOrEqual(t, after, 2*time.Minute)
			assert.LessOrEqual(t, after, 3*time.Minute)
		})
	}
}

// Never said: there is nothing to cancel, and it is given again.
func TestACrossingKnownUnsaidIsNeverCancelled(t *testing.T) {
	h, runways, id := unheardAtTheLine(t)
	said, _ := stopped(t, h, runways, 4*time.Minute+20*time.Second)
	require.Nil(t, said)
	unsaid(t, h, id)
	assert.False(t, held25(runways))
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
}

// cancelledUnheard is that aircraft once nothing will be known of its crossing any more.
func cancelledUnheard(t *testing.T) (*scenario.Harness, *authority, string, *contract.Transmission) {
	t.Helper()
	h, runways, id := unheardAtTheLine(t)
	said, after := stopped(t, h, runways, 10*time.Minute)
	require.NotNil(t, said)
	require.Equal(t, crossingCancelled, said.Text)
	require.Equal(t, 4*time.Minute+30*time.Second, after)
	return h, runways, id, said
}

// It may have heard the crossing, so nobody else has the runway until it has heard that
// it is cancelled.
func TestACrossingNothingIsKnownOfIsCancelledAndTheRunwayKept(t *testing.T) {
	h, runways, _, first := cancelledUnheard(t)
	again, after := stopped(t, h, runways, 10*time.Minute)
	require.NotNil(t, again, "a pilot who was never told is told again")
	assert.Equal(t, crossingCancelled, again.Text)
	assert.Equal(t, 6*time.Minute, after)
	assert.True(t, first.StaleAt.Before(again.StaleAt.Add(-4*time.Minute)), "and the first one is not still in line")
	assert.False(t, again.OwedSince.After(first.OwedSince), "whose place it has")

	delivered(t, h, first.ID, true)
	assert.Nil(t, reportAfter(t, h, time.Second).Transmission)
	assert.False(t, held25(runways), "it has heard one of them")
}

// The crossing's own result comes after 500 seconds.
func TestTheResultOfACrossingAlreadyCancelledStillCounts(t *testing.T) {
	t.Run("played", func(t *testing.T) {
		h, runways, id, cancelled := cancelledUnheard(t)
		reportAfter(t, h, 230*time.Second)
		delivered(t, h, id, true)
		said, _ := stopped(t, h, runways, time.Minute)
		assert.Nil(t, said)
		delivered(t, h, cancelled.ID, true)
		reportAfter(t, h, time.Second)
		assert.False(t, held25(runways))
	})
	t.Run("never said", func(t *testing.T) {
		h, runways, id, cancelled := cancelledUnheard(t)
		reportAfter(t, h, 60*time.Second)
		unsaid(t, h, id)
		assert.Nil(t, reportAfter(t, h, time.Second).Transmission, "the cancellation is still to come")
		assert.False(t, held25(runways), "it cannot go on a clearance nobody said")
		unsaid(t, h, cancelled.ID)
		again := reportAfter(t, h, time.Second)
		require.NotNil(t, again.Transmission)
		assert.Contains(t, again.Transmission.Text, "cross runway two five")
	})
}

// SKW5402 was told 24 times, two minutes apart, and none of the 21 that played counted,
// because each came after the next had been said.
func TestACancellationIsNotSaidAgainWhileItsResultMayCome(t *testing.T) {
	h, runways, id := cancelledAtTheLine(t)
	said, _ := stopped(t, h, runways, 5*time.Minute+30*time.Second)
	require.Nil(t, said)
	delivered(t, h, id, true)
	assert.Nil(t, reportAfter(t, h, time.Second).Transmission)
	assert.False(t, held25(runways))
}

// Asked for again across the clearance, it is said twice, and the second may play when
// the first did not.
func TestACrossingSaidTwiceIsWithdrawnOnlyWhenNeitherPlayed(t *testing.T) {
	for _, played := range []bool{true, false} {
		h, runways, id := unheardAtTheLine(t)
		repeated, err := h.Pilot(t.Context(), "request crossing runway two five")
		require.NoError(t, err)
		require.NotNil(t, repeated.Transmission)
		require.Contains(t, repeated.Transmission.Text, "cross runway two five")
		unsaid(t, h, id)
		assert.True(t, held25(runways), "it may still hear the other")
		delivered(t, h, repeated.Transmission.ID, played)
		assert.Equal(t, played, held25(runways))
		assert.Equal(t, played, towerState(t, h).Crossing.Heard)
	}
}

// Asking again before the cancellation has played does not make Tower forget that the
// first crossing was heard.
func TestACrossingAskedForAgainBeforeItsCancellationPlayedIsStillHeard(t *testing.T) {
	h, runways, _ := cancelledAtTheLine(t)
	again, err := h.Press(t.Context(), "request_crossing")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	require.Contains(t, again.Transmission.Text, "cross runway two five")
	unsaid(t, h, again.Transmission.ID)
	assert.True(t, held25(runways))
}

// Read back by voice, it is heard, whatever becomes of the report that it played.
func TestTheTimeToCrossCountsFromReadingItBack(t *testing.T) {
	h, runways := ottawa(t, &speaking{turns: []judgementStub{
		{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}})
	_, err := h.Coordination(t.Context(), lentToCross("25", "14"))
	require.NoError(t, err)
	checksIn(t, h.World(contract.WorldView{Ownship: besideRunway25(185, 130)}))
	said, _ := stopped(t, h, runways, 100*time.Second)
	require.Nil(t, said)
	_, err = h.Pilot(t.Context(), "cross runway two five, test one two three")
	require.NoError(t, err)
	require.True(t, towerState(t, h).Crossing.ReadBack)
	said, after := stopped(t, h, runways, 5*time.Minute)
	require.NotNil(t, said)
	assert.Equal(t, crossingCancelled, said.Text)
	assert.GreaterOrEqual(t, after, 2*time.Minute)
}

// offTheChannel is an aircraft that heard its crossing, did not go, and changed channel
// before it could be told that it is cancelled.
func offTheChannel(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways, id := cancelledAtTheLine(t)
	delivered(t, h, id, false)
	h.Tune(groundChannel)
	for range 30 {
		require.Nil(t, reportAfter(t, h, time.Minute).Transmission)
		require.True(t, held25(runways), "it may still go")
	}
	return h, runways
}

func TestTheRunwayOfAnAircraftThatCannotBeToldComesBack(t *testing.T) {
	told := func(t *testing.T, h *scenario.Harness) {
		said := reportAfter(t, h.Tune(towerChannel), time.Second)
		require.NotNil(t, said.Transmission)
		require.Equal(t, crossingCancelled, said.Transmission.Text)
		delivered(t, h, said.Transmission.ID, true)
		reportAfter(t, h, time.Second)
	}
	for name, ends := range map[string]func(*testing.T, *scenario.Harness){
		"back on the channel": told,
		"sent here again by Ground": func(t *testing.T, h *scenario.Harness) {
			_, err := h.Coordination(t.Context(), lentToCross("25", "14"))
			require.NoError(t, err)
			told(t, h)
		},
		"across": func(t *testing.T, h *scenario.Harness) {
			reportAfter(t, h.World(beside25At(185, -200, 12)), time.Second)
		},
		"taxied away": func(t *testing.T, h *scenario.Harness) {
			reportAfter(t, h.World(beside25At(185, 400, 12)), time.Second)
		},
		"flight over": func(t *testing.T, h *scenario.Harness) {
			_, err := h.WorldChanged(t.Context(), contract.WorldSessionEnded, "")
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := offTheChannel(t)
			ends(t, h)
			assert.False(t, held25(runways))
		})
	}
}

// When a crossing was said is forgotten once it is heard. Cancelled for not starting and
// given again, the new one's result is waited for from when that was said.
func TestACrossingGivenAgainAfterOneWasHeardIsWaitedForAnew(t *testing.T) {
	h, runways, cancellation := cancelledAtTheLine(t)
	require.Zero(t, towerState(t, h).Crossing.SaidAt)
	delivered(t, h, cancellation, true)
	again, err := h.Press(t.Context(), "request_crossing")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	require.Contains(t, again.Transmission.Text, "cross runway two five")
	require.NotZero(t, towerState(t, h).Crossing.SaidAt)

	said, after := stopped(t, h, runways, 10*time.Minute)
	require.NotNil(t, said)
	assert.Equal(t, crossingCancelled, said.Text)
	assert.Equal(t, 4*time.Minute+30*time.Second, after)
}

// Told every six minutes that its crossing is cancelled, and nothing heard of it. Only
// the last three are remembered. One forgotten does not give the runway back.
func TestTheLastThreeCancellationsOfACrossingAreRemembered(t *testing.T) {
	h, runways, _, first := cancelledUnheard(t)
	said := []string{first.ID}
	for range 4 {
		again, after := stopped(t, h, runways, 10*time.Minute)
		require.NotNil(t, again)
		require.Equal(t, crossingCancelled, again.Text)
		require.Equal(t, 6*time.Minute, after)
		said = append(said, again.ID)
	}
	assert.Equal(t, said[2:], towerState(t, h).Crossing.Cancelled.Awaiting)

	delivered(t, h, said[0], true)
	reportAfter(t, h, time.Second)
	assert.True(t, held25(runways), "too long ago to be remembered")
	delivered(t, h, said[2], true)
	reportAfter(t, h, time.Second)
	assert.False(t, held25(runways))
}
