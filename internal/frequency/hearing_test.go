package frequency_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

const ottawaGround = contract.FrequencyHz(121_900_000)

var errUnreadable = errors.New("record unreadable")

// fakeHearings is who owes what, by the id of what was said.
type fakeHearings struct {
	mu   sync.Mutex
	owed map[string][]string
	err  error
}

func (f *fakeHearings) Expect(_ context.Context, id string, _ contract.FrequencyHz, _ frequency.Site, listeners []string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owed[id] = listeners
	return nil
}

func (f *fakeHearings) Heard(_ context.Context, id, listener string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owed[id] = slices.DeleteFunc(slices.Clone(f.owed[id]), func(owes string) bool { return owes == listener })
	return nil
}

func (f *fakeHearings) Owed(_ context.Context, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owed[id], f.err
}

func (f *fakeHearings) OwedOn(context.Context, contract.FrequencyHz, frequency.Site) (map[string][]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owed, f.err
}

// only is a cockpit check that these listeners alone pass.
func only(present ...string) func(context.Context, string) bool {
	return func(_ context.Context, listener string) bool { return slices.Contains(present, listener) }
}

func TestAChannelIsClearOnceEveryCockpitStillOnItHasHeard(t *testing.T) {
	for name, test := range map[string]struct {
		owed      map[string][]string
		listening func(context.Context, string) bool
		clear     bool
		left      map[string][]string
	}{
		"nothing was said": {map[string][]string{}, only("pilot"), true, map[string][]string{}},
		"a pilot is still hearing it": {map[string][]string{"call": {"pilot"}}, only("pilot"), false,
			map[string][]string{"call": {"pilot"}}},
		"the pilot who owed it has gone": {map[string][]string{"call": {"gone"}}, only("pilot"), true,
			map[string][]string{"call": {}}},
		"one has gone and one is still hearing": {map[string][]string{"call": {"gone", "pilot"}, "reply": {"gone"}}, only("pilot"), false,
			map[string][]string{"call": {"pilot"}, "reply": {}}},
		"with no way to ask, everyone is there": {map[string][]string{"call": {"pilot"}}, nil, false,
			map[string][]string{"call": {"pilot"}}},
	} {
		t.Run(name, func(t *testing.T) {
			hearings := &fakeHearings{owed: test.owed}
			clear, err := frequency.Heard(t.Context(), hearings, ottawaGround, frequency.Site{}, test.listening)
			require.NoError(t, err)
			assert.Equal(t, test.clear, clear)
			assert.Equal(t, test.left, hearings.owed, "only a pilot who has gone is let off")
		})
	}
}

// Losing the record costs the courtesy and never the transmission.
func TestAChannelWhoseRecordCannotBeReadIsClear(t *testing.T) {
	hearings := &fakeHearings{owed: map[string][]string{"call": {"pilot"}}, err: errUnreadable}
	clear, err := frequency.Heard(t.Context(), hearings, ottawaGround, frequency.Site{}, only("pilot"))
	assert.True(t, clear)
	assert.ErrorIs(t, err, errUnreadable, "and whoever asked is told why")

	hearings.err = nil
	clear, err = frequency.Heard(t.Context(), hearings, 0, frequency.Site{}, only("pilot"))
	assert.True(t, clear, "nobody is tuned to no channel")
	assert.NoError(t, err)

	clear, err = frequency.Heard(t.Context(), nil, ottawaGround, frequency.Site{}, only("pilot"))
	assert.True(t, clear, "a console that keeps no record waits for nobody")
	assert.NoError(t, err)
}

func TestAWaitEndsWhenTheLastPilotHasHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hearings := &fakeHearings{owed: map[string][]string{"call": {"first", "second"}}}
		began := time.Now()
		done := make(chan error, 1)
		go func() {
			done <- frequency.AwaitHearing(t.Context(), hearings, "call", began.Add(frequency.LongestHearing), only("first", "second"), nil)
		}()

		time.Sleep(3100 * time.Millisecond)
		synctest.Wait()
		require.NoError(t, hearings.Heard(t.Context(), "call", "first"))
		time.Sleep(3 * time.Second)
		synctest.Wait()
		assert.Empty(t, done, "one pilot is still hearing it")

		require.NoError(t, hearings.Heard(t.Context(), "call", "second"))
		require.NoError(t, <-done)
		assert.Less(t, time.Since(began), 7*time.Second, "and nobody waits on once both have")
	})
}

func TestAWaitIsNotHeldByAPilotWhoLeavesInTheMiddle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hearings := &fakeHearings{owed: map[string][]string{"call": {"pilot"}}}
		began := time.Now()
		tuned := func(context.Context, string) bool { return time.Since(began) < 5*time.Second }
		require.NoError(t, frequency.AwaitHearing(t.Context(), hearings, "call", began.Add(frequency.LongestHearing), tuned, nil))
		assert.InDelta(t, 5, time.Since(began).Seconds(), 1)
		assert.Empty(t, hearings.owed["call"], "what it would have heard is no longer owed")
	})
}

func TestAWaitGivesUpAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hearings := &fakeHearings{owed: map[string][]string{"call": {"pilot"}}}
		began := time.Now()
		require.NoError(t, frequency.AwaitHearing(t.Context(), hearings, "call", began.Add(10*time.Second), only("pilot"), nil))
		assert.InDelta(t, 10, time.Since(began).Seconds(), 1)
		assert.Equal(t, []string{"pilot"}, hearings.owed["call"], "a pilot who is still there still owes it")

		// The deadline is on the caller's clock, where it has one.
		again := time.Now()
		late := func() time.Time { return began.Add(time.Hour) }
		require.NoError(t, frequency.AwaitHearing(t.Context(), hearings, "call", began.Add(30*time.Minute), only("pilot"), late))
		assert.Zero(t, time.Since(again))
	})
}

func TestAWaitStopsWithItsCallerOrItsRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hearings := &fakeHearings{owed: map[string][]string{"call": {"pilot"}}}
		began := time.Now()
		deadline := began.Add(frequency.LongestHearing)

		stopping, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		assert.ErrorIs(t, frequency.AwaitHearing(stopping, hearings, "call", deadline, nil, nil), context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(began))

		hearings.err = errUnreadable
		assert.ErrorIs(t, frequency.AwaitHearing(t.Context(), hearings, "call", deadline, nil, nil), errUnreadable)
		assert.NoError(t, frequency.AwaitHearing(t.Context(), nil, "call", deadline, nil, nil), "no record, no wait")
		assert.Equal(t, time.Second, time.Since(began), "neither of which waits at all")
	})
}
