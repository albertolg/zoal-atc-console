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

type fixedOrder uint64

func (o fixedOrder) Assign(context.Context, string, string) (uint64, error) { return uint64(o), nil }

type flakyOrder struct{ fail bool }

func (o *flakyOrder) Assign(context.Context, string, string) (uint64, error) {
	if o.fail {
		return 0, errors.New("redis down")
	}
	return 7, nil
}
