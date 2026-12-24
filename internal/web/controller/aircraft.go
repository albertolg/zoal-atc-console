package controller

import (
	"log/slog"
	"net/http"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// Aircraft accepts an aircraft's socket and hands it to the gateway, which
// owns it from then on. The credential is checked before this, by
// middleware.Aircraft.
type Aircraft struct {
	Gateway *gateway.Server
	Log     *slog.Logger
}

// Connect upgrades the request to a WebSocket and serves it until it closes.
func (a *Aircraft) Connect(c *gin.Context) {
	// An instance that cannot see shared state must not take on a new
	// aircraft: it could not tell whether another console already owns it,
	// and two consoles answering one pilot is worse than one turning them
	// away. Flights already connected keep being served — dropping a pilot
	// mid-flight over a blip is the worse trade.
	if !a.Gateway.Healthy() {
		a.Log.Warn("upgrade refused", "remote_addr", c.Request.RemoteAddr, "reason", "shared state is unreachable")
		view.Text(c, http.StatusServiceUnavailable, "console is not ready")
		return
	}

	// The client offers no Origin, no User-Agent, no subprotocol and no
	// extensions, so nothing may be required of it. Compression in particular
	// must stay off: it neither offers permessage-deflate nor could inflate a
	// reply that used it.
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		a.Log.Warn("upgrade failed", "remote_addr", c.Request.RemoteAddr, "error", err)
		return
	}
	a.Gateway.Serve(c.Request.Context(), conn, c.Request.RemoteAddr)
}
