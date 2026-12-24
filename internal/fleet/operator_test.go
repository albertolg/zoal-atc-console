package fleet

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// An operator's call lands on whichever console the load balancer picks, and
// only the one flying the fleet can carry it out. A removal sent to the other
// was answered 204 having done nothing. It is put in line in Redis, and the
// fleet's holder carries it out on its next tick.
func TestAnOperatorsRequestToAnyConsoleIsCarriedOutByTheFleetsHolder(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, b := newConsole(t, prefix, "console-a"), newConsole(t, prefix, "console-b")
	ctx := t.Context()
	a.holder.tick(ctx)
	require.True(t, a.holder.Holding())
	a.board(t)
	t.Cleanup(func() { a.holder.handOver(context.Background(), "test", false) })
	var served []fleetRequest
	a.holder.serve = func(ctx context.Context, request fleetRequest) {
		served = append(served, request)
		require.NoError(t, a.cockpit.Leave(ctx, request.FlightID, "operator"))
	}
	b.holder.serve = func(context.Context, fleetRequest) { t.Fatal("a console not flying the fleet carried out a request") }

	body, err := json.Marshal(fleetRequest{Kind: requestLeave, FlightID: taxiing.FlightID})
	require.NoError(t, err)
	require.NoError(t, b.holder.store.Request(ctx, body), "asked of the console not flying the fleet")
	b.holder.tick(ctx)

	a.holder.tick(ctx)
	require.Len(t, served, 1)
	assert.Equal(t, taxiing.FlightID, served[0].FlightID)
	assert.NotContains(t, a.cockpit.Aboard(), taxiing.FlightID, "the aircraft left")
	_, found, err := a.holder.store.NextRequest(ctx)
	require.NoError(t, err)
	assert.False(t, found, "carried out once")
}

// An operator's aircraft needs a callsign and both ends, written the way the
// navdata writes them.
func TestABoardRequestIsNormalized(t *testing.T) {
	request := BoardRequest{Callsign: " aca451 ", Airport: "cyow", Destination: "cyyz"}
	require.NoError(t, request.Normalize())
	assert.Equal(t, "ACA451", request.Callsign)
	assert.Equal(t, "CYOW", request.Airport)
	assert.Equal(t, "CYYZ", request.Destination)
	assert.ErrorIs(t, (&BoardRequest{Callsign: "ACA451"}).Normalize(), ErrBoardIncomplete)
}
