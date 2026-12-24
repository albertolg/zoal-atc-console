package gateway_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// On 15 December ACA4109 sent nothing for over half an hour on a socket that
// stayed open, its record expired, and it was sent no traffic afterwards: the
// hello that asked for it is said only once a connection.
func TestASilentAircraftKeepsItsFlightRecordWhileItsSocketIsOpen(t *testing.T) {
	const linger = time.Second
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	records := redisstore.NewFlightStore(shared, linger)
	f := newFacilityOn(t, shared, gateway.Config{LeaseRenew: 100 * time.Millisecond, Records: records}, "")
	go func() { _ = f.server.Run(t.Context()) }()

	paused := f.mustDial()
	paused.say(wire.Hello{Type: wire.TypeHello, ClientID: "ACA4109", Protocol: 1})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, "plugin.connected", &connected))
	// What the flight projection writes of the hello.
	require.NoError(t, records.Opened(t.Context(), connected.FlightID, "ACA4109", connected.Epoch, time.Now()))
	require.NoError(t, records.Capable(t.Context(), connected.FlightID, connected.Epoch,
		[]string{wire.CapabilityTraffic}, contract.LanguageOf("fr")))

	time.Sleep(3 * linger)

	record, found, err := records.Load(t.Context(), connected.FlightID)
	require.NoError(t, err)
	require.True(t, found, "the record expired under an open socket")
	assert.True(t, record.Can(wire.CapabilityTraffic))
	assert.Equal(t, "fr", record.Language.Code())
	listed, err := records.List(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 1, "the flight aged off the index under an open socket")

	require.NoError(t, paused.conn.CloseNow())
	assert.Eventually(t, func() bool {
		_, found, err := records.Load(t.Context(), connected.FlightID)
		return err == nil && !found
	}, 10*linger, 50*time.Millisecond, "the record outlived its socket and its linger")
}
