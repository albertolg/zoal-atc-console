package controller_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func aircraftLeg(t *testing.T) (*gateway.Server, *httptest.Server) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	own, err := redisstore.NewOwnershipStore(shared, "console-a", 0)
	require.NoError(t, err)
	turns, err := turn.NewOpenTurns(redisstore.NewTurnOrderStore(shared))
	require.NoError(t, err)
	server, err := gateway.NewServer(own, turns, redisstore.NewStreams(shared), gateway.Config{Console: "console-a"}, quiet)
	require.NoError(t, err)
	listening := httptest.NewServer(web.New(web.Router{Aircraft: server}, quiet))
	t.Cleanup(listening.Close)
	return server, listening
}

// The shipped client cannot inflate a compressed frame, so compression stays
// off even for a client that offers it, and the socket reaches the gateway,
// which answers the aircraft's hello.
func TestAnAircraftIsHandedToTheGatewayUncompressed(t *testing.T) {
	t.Parallel()
	_, listening := aircraftLeg(t)
	conn, upgraded, err := websocket.Dial(t.Context(), listening.URL+gateway.Path,
		&websocket.DialOptions{CompressionMode: websocket.CompressionContextTakeover})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	assert.Equal(t, http.StatusSwitchingProtocols, upgraded.StatusCode)
	assert.Empty(t, upgraded.Header.Get("Sec-WebSocket-Extensions"))

	hello, err := wire.Encode(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "7a90cf648896d57d"})
	require.NoError(t, err)
	require.NoError(t, conn.Write(t.Context(), websocket.MessageText, hello))
	kind, greeting, err := conn.Read(t.Context())
	require.NoError(t, err)
	assert.Equal(t, websocket.MessageText, kind)
	frame, err := wire.DecodeToAircraft(greeting)
	require.NoError(t, err)
	assert.IsType(t, &wire.GUIEvent{}, frame)
}

// A console that is going, or cannot see who owns a flight, takes no new
// aircraft: two consoles answering one pilot is worse than one refusing.
func TestAConsoleThatIsNotReadyTakesNoAircraft(t *testing.T) {
	t.Parallel()
	server, listening := aircraftLeg(t)
	server.Shutdown(t.Context())
	_, refused, err := websocket.Dial(t.Context(), listening.URL+gateway.Path, nil)
	require.Error(t, err)
	require.NotNil(t, refused)
	assert.Equal(t, http.StatusServiceUnavailable, refused.StatusCode)
}

func TestARequestThatIsNoUpgradeIsNotAnAircraft(t *testing.T) {
	t.Parallel()
	_, listening := aircraftLeg(t)
	response, err := listening.Client().Get(listening.URL + gateway.Path)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	assert.Equal(t, http.StatusUpgradeRequired, response.StatusCode)
}
