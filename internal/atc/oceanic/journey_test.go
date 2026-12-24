package oceanic_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

type reissuable struct {
	mu        sync.Mutex
	clearance string
}

func (b *reissuable) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *reissuable) Withdraw(context.Context, string, string) error     { return nil }
func (b *reissuable) Strip(context.Context, string) (contract.Strip, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return contract.Strip{FlightID: "flight-1", Facility: "CYUL", ClearanceID: b.clearance}, true, nil
}

// A flight keeps one ID for every journey it flies. A new clearance is a new
// journey, and Oceanic's record of the last crossing does not answer for the
// next one (C32).
func TestANewClearanceIsANewCrossing(t *testing.T) {
	board := &reissuable{clearance: "cx-1"}
	h, err := scenario.New(oceanic.New(oceanic.Dependencies{
		Model: judging("radio_check", 0.94, nil), Airspace: areas(), Strips: board,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic", FrequencyHz: gander})
	h.Tune(gander).World(overWater(-45, 35000))

	for range 2 {
		_, err := h.Pilot(context.Background(), "gander, test one two three, radio check")
		require.NoError(t, err)
	}
	require.Equal(t, uint64(2), oceanicState(t, h).PilotTurns)

	board.mu.Lock()
	board.clearance = "cx-2"
	board.mu.Unlock()
	_, err = h.Pilot(context.Background(), "gander, test one two three, radio check")
	require.NoError(t, err)
	state := oceanicState(t, h)
	assert.Equal(t, "cx-2", state.Clearance)
	assert.Equal(t, uint64(1), state.PilotTurns, "the last crossing's turns are not this one's")
}
