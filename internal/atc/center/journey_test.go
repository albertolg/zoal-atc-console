package center_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reissuable is a strip board whose clearance can be replaced, the way Delivery
// replaces it for the next journey.
type reissuable struct {
	mu    sync.Mutex
	strip contract.Strip
}

func (b *reissuable) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *reissuable) Withdraw(context.Context, string, string) error     { return nil }
func (b *reissuable) Strip(context.Context, string) (contract.Strip, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.strip, b.strip.FlightID != "", nil
}
func (b *reissuable) reissue(clearance string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.strip.ClearanceID = clearance
}

// Flown CYYZ to CYUL and then CYUL to LOWW without pressing "new flight",
// Montreal Center still held the first leg and answered the second leg's
// check-in "roger". A new clearance is a new journey, and Center starts from
// nothing; the same clearance keeps everything (C32).
func TestANewClearanceIsANewJourney(t *testing.T) {
	board := &reissuable{strip: departing(12000, 34000).strip}
	h := enroute(t, judging("check_in", 0.95, map[string]string{}), board, flying(-74, 13000, 270))

	first, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "radar contact")
	require.Equal(t, "cx-1", centerState(t, h).Clearance)

	again, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.NotContains(t, again.Transmission.Text, "radar contact", "the same journey is not identified twice")

	board.reissue("cx-2")
	next, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, next.Transmission)
	assert.Contains(t, next.Transmission.Text, "radar contact", "the next journey is identified afresh")
	assert.Equal(t, "cx-2", centerState(t, h).Clearance)
}

// A record written before clearances were recorded here names none. Out of
// CYUL for KMIA, Center's record of the HABBS7 arrival into CYUL took the new
// clearance as its own and answered "request direct FAWNS" with "contact
// Montreal Arrival". A record that has worked the aircraft and names no
// clearance is about another journey.
func TestARecordNamingNoClearanceIsNotTheNewJourneys(t *testing.T) {
	board := &reissuable{}
	h := enroute(t, judging("check_in", 0.95, map[string]string{}), board, flying(-74, 13000, 270))
	first, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.Contains(t, first.Transmission.Text, "radar contact")
	require.Empty(t, centerState(t, h).Clearance)

	board.mu.Lock()
	board.strip = departing(12000, 34000).strip
	board.mu.Unlock()
	next, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, next.Transmission)
	assert.Contains(t, next.Transmission.Text, "radar contact", "the old record is not this journey's")
	assert.Equal(t, "cx-1", centerState(t, h).Clearance)
}
