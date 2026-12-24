package turn_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A transcribed turn takes its place in the order the pilot spoke and keeps
// the radio frozen when the button went down.
func TestAClaimedTurnIsOrderedAndKeepsItsRadio(t *testing.T) {
	client, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	order := redisstore.NewTurnOrderStore(client)
	open, err := turn.NewOpenTurns(order)
	require.NoError(t, err)

	start := turn.Started{
		TurnID: "turn-1", FlightID: "flight-1", SessionID: "session-1", Sequence: 44,
		Radio: turn.RadioCapture{
			TransmitCOM: 1, FrequencyHz: contract.FrequencyHz(121900000),
			ObservedAt: time.Unix(9, 0), Certain: true,
		},
		CapturedAt: time.Unix(10, 0),
	}
	require.NoError(t, open.Begin(start))
	claimed, ordinal, err := open.Claim(context.Background(), start.TurnID)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), ordinal)
	assert.Equal(t, start, claimed)

	_, _, err = open.Claim(context.Background(), start.TurnID)
	assert.ErrorIs(t, err, turn.ErrNotOpen, "a turn is closed once")

	again, err := order.Assign(context.Background(), start.FlightID, start.TurnID)
	require.NoError(t, err)
	assert.Equal(t, ordinal, again)
}

// A cancelled turn takes no place in the order, so nothing waits behind it.
func TestACancelledTurnIsNeverOrdered(t *testing.T) {
	open, err := turn.NewOpenTurns(fixedOrder(1))
	require.NoError(t, err)
	require.NoError(t, open.Begin(turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Now()}))
	open.Cancel("turn")
	_, _, err = open.Claim(context.Background(), "turn")
	assert.ErrorIs(t, err, turn.ErrNotOpen)
}

// An ordinal that could not be assigned leaves the turn for a retry.
func TestAFailedClaimCanBeRetried(t *testing.T) {
	order := &flakyOrder{fail: true}
	open, err := turn.NewOpenTurns(order)
	require.NoError(t, err)
	require.NoError(t, open.Begin(turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Now()}))
	_, _, err = open.Claim(context.Background(), "turn")
	require.Error(t, err)
	order.fail = false
	_, ordinal, err := open.Claim(context.Background(), "turn")
	require.NoError(t, err)
	assert.Equal(t, uint64(7), ordinal)
}

// A turn that could not be placed or gated later is refused when the button
// goes down, and one refused is not left open.
func TestATurnThatCannotBePlacedIsNotOpened(t *testing.T) {
	radio := turn.RadioCapture{FrequencyHz: 121900000, ObservedAt: time.Unix(9, 0), Certain: true}
	for name, spoil := range map[string]func(*turn.Started){
		"no flight":                     func(s *turn.Started) { s.FlightID = " " },
		"no capture time":               func(s *turn.Started) { s.CapturedAt = time.Time{} },
		"a certain radio on no channel": func(s *turn.Started) { s.Radio.FrequencyHz = 0 },
		"a certain radio seen at no time": func(s *turn.Started) {
			s.Radio.ObservedAt = time.Time{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			open, err := turn.NewOpenTurns(fixedOrder(1))
			require.NoError(t, err)
			start := turn.Started{TurnID: "turn", FlightID: "flight", Radio: radio, CapturedAt: time.Unix(10, 0)}
			spoil(&start)
			require.Error(t, open.Begin(start))
			_, _, err = open.Claim(t.Context(), "turn")
			assert.ErrorIs(t, err, turn.ErrNotOpen)
		})
	}

	open, err := turn.NewOpenTurns(fixedOrder(1))
	require.NoError(t, err)
	assert.Error(t, open.Begin(turn.Started{FlightID: "flight", CapturedAt: time.Unix(10, 0)}), "a turn with no name")
	assert.NoError(t, open.Begin(turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Unix(10, 0)}),
		"a radio the client did not name is uncertain, not refused")
}

// The radio is frozen when the button goes down: a second start for the same
// turn, after the pilot has retuned, does not move it.
func TestAStartSentTwiceKeepsTheFirstRadio(t *testing.T) {
	open, err := turn.NewOpenTurns(fixedOrder(1))
	require.NoError(t, err)
	start := turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Unix(10, 0),
		Radio: turn.RadioCapture{FrequencyHz: 121900000, ObservedAt: time.Unix(9, 0), Certain: true}}
	require.NoError(t, open.Begin(start))
	retuned := start
	retuned.Radio.FrequencyHz = 118700000
	require.Error(t, open.Begin(retuned))

	claimed, _, err := open.Claim(t.Context(), "turn")
	require.NoError(t, err)
	assert.Equal(t, start, claimed)
}

// Two transcripts for one turn cannot both close it: the second is told the
// first is still being placed, so the turn is published once.
func TestATurnBeingClosedIsNotClosedTwice(t *testing.T) {
	order := &heldOrder{asked: make(chan struct{}), answer: make(chan error)}
	open, err := turn.NewOpenTurns(order)
	require.NoError(t, err)
	require.NoError(t, open.Begin(turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Unix(10, 0)}))

	first := make(chan error, 1)
	go func() {
		_, _, err := open.Claim(context.Background(), "turn")
		first <- err
	}()
	<-order.asked
	_, _, err = open.Claim(t.Context(), "turn")
	assert.ErrorIs(t, err, turn.ErrFinishing)
	order.answer <- nil
	assert.NoError(t, <-first)
}

// A pilot who cancels while the turn's place is being asked for has cancelled
// it, even where the asking failed and the turn would have been kept to retry.
func TestATurnCancelledWhileItsPlaceFailedStaysCancelled(t *testing.T) {
	order := &heldOrder{asked: make(chan struct{}), answer: make(chan error)}
	open, err := turn.NewOpenTurns(order)
	require.NoError(t, err)
	require.NoError(t, open.Begin(turn.Started{TurnID: "turn", FlightID: "flight", CapturedAt: time.Unix(10, 0)}))

	first := make(chan error, 1)
	go func() {
		_, _, err := open.Claim(context.Background(), "turn")
		first <- err
	}()
	<-order.asked
	open.Cancel("turn")
	down := errors.New("redis down")
	order.answer <- down
	require.ErrorIs(t, <-first, down)
	_, _, err = open.Claim(t.Context(), "turn")
	assert.ErrorIs(t, err, turn.ErrNotOpen)
}

func TestTurnsCannotBeOpenedWithNothingToOrderThem(t *testing.T) {
	_, err := turn.NewOpenTurns(nil)
	assert.Error(t, err)
}

// heldOrder answers only when the test says so.
type heldOrder struct {
	asked  chan struct{}
	answer chan error
}

func (o *heldOrder) Assign(context.Context, string, string) (uint64, error) {
	o.asked <- struct{}{}
	return 1, <-o.answer
}

type fixedOrder uint64

func (o fixedOrder) Assign(context.Context, string, string) (uint64, error) { return uint64(o), nil }

type flakyOrder struct{ fail bool }

func (o *flakyOrder) Assign(context.Context, string, string) (uint64, error) {
	if o.fail {
		return 0, errors.New("redis down")
	}
	return 7, nil
}
