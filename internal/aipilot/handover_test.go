package aipilot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A cockpit holds a reply unacknowledged while it says it out, and a fleet
// handed to another console in that window left the reply pending under the
// old console's name. The next cockpit read only new frames, so the aircraft
// never answered it and its controller waited on a readback that could not
// come. The cockpit that takes the aircraft over hears what was left, and an
// older lease's frame is reported not played, so the controller says it again.
func TestACockpitTakingAnAircraftOverHearsWhatTheLastOneLeft(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	stream := gateway.EgressStream(aircraft.FlightID)
	require.NoError(t, r.streams.EnsureGroup(ctx, stream, gateway.EgressGroup))
	left, err := gateway.NewEgressEnvelope("tx-left:egress", time.Now(), aircraft.FlightID, 999,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 11, Text: "Air Canada four fifty one, readback correct."})
	require.NoError(t, err)
	_, err = r.streams.Publish(ctx, stream, left)
	require.NoError(t, err)
	taken, err := r.streams.ReadNew(ctx, stream, gateway.EgressGroup, "console-gone", 16, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, taken, 1, "the last console took it off the radio and stopped")

	require.NoError(t, r.cockpit.Board(ctx, aircraft, parked))
	t.Cleanup(func() { _ = r.cockpit.Leave(context.Background(), aircraft.FlightID, "test") })

	result := decode[gateway.DeliveryResult](t, r.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.Equal(t, uint64(11), result.Generation)
	assert.False(t, result.OK, "heard under another lease: reported not played")
}
