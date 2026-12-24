package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// ReadLimit is what the console will accept in one frame. A thirty-second
// push-to-talk turn is 960KB of PCM, about 1.3MB once base64'd, and arrives as
// one unfragmented text frame.
const ReadLimit = 4 << 20

// MaxFrameToAircraft is what the client will accept. Anything larger closes its
// socket with "websocket frame too large", so the console refuses to send it
// rather than causing a disconnect it would then be puzzled by.
const MaxFrameToAircraft = 1 << 20

// sendQueue is how many frames may be waiting for a slow aircraft. Past this the
// socket is wedged rather than busy, and the honest response is to close it: the
// client redials after a second and re-syncs everything.
const sendQueue = 64

// DefaultKeepalive is a quarter of the shortest idle timeout seen between a
// pilot and the console (126 s).
const DefaultKeepalive = 30 * time.Second

// pingWait bounds a keepalive ping. The client never answers, so every ping
// ends here; the socket is not judged by it.
const pingWait = 5 * time.Second

// ErrSendQueueFull reports a connection that stopped draining.
var ErrSendQueueFull = errors.New("gateway: send queue full")

// session is one aircraft socket, entirely local to this console instance. It
// is the pipe and nothing else; everything shared about the flight lives in
// Redis, which is what lets a controller run on an instance holding no sockets.
type session struct {
	conn *websocket.Conn
	log  *slog.Logger

	flightID  string
	send      chan []byte
	keepalive time.Duration

	// ready gates every outbound write until the first inbound frame has been
	// read.
	//
	// This is not a nicety. The client reads its handshake response in 512-byte
	// chunks and throws away whatever followed the blank line in the last chunk,
	// so a frame that shares a TCP segment with the 101 response is silently
	// eaten and the stream desynchronises. Waiting for the aircraft to speak
	// first makes that impossible by construction rather than by remembering
	// not to do it.
	ready     chan struct{}
	readyOnce sync.Once

	closeOnce sync.Once
	closed    chan struct{}
}

func newSession(conn *websocket.Conn, keepalive time.Duration, log *slog.Logger) *session {
	return &session{
		conn:      conn,
		log:       log,
		send:      make(chan []byte, sendQueue),
		keepalive: keepalive,
		ready:     make(chan struct{}),
		closed:    make(chan struct{}),
	}
}

// enqueue queues an already-encoded frame for the wire. It never blocks: an
// aircraft that has stopped reading gets closed, not waited on.
func (s *session) enqueue(payload []byte) error {
	if len(payload) > MaxFrameToAircraft {
		return fmt.Errorf("gateway: frame is %d bytes, over the client's %d limit",
			len(payload), MaxFrameToAircraft)
	}

	select {
	case <-s.closed:
		return errors.New("gateway: session closed")
	default:
	}

	select {
	case s.send <- payload:
		return nil
	default:
		s.log.Warn("send queue full", "flight_id", s.flightID)
		s.closeWith(websocket.StatusPolicyViolation, "send queue full")
		return ErrSendQueueFull
	}
}

// writeLoop drains the send queue. It starts writing only once the aircraft has
// sent something, for the reason on the ready field.
func (s *session) writeLoop(ctx context.Context) {
	select {
	case <-s.ready:
	case <-ctx.Done():
		return
	case <-s.closed:
		return
	}

	idle := time.NewTimer(s.keepalive)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.closed:
			return
		case <-idle.C:
			go s.ping(ctx)
			idle.Reset(s.keepalive)
		case payload := <-s.send:
			idle.Reset(s.keepalive)
			// A write deadline, not a read one: the client never pings, so
			// silence from it means nothing, but a write that cannot complete
			// means the socket is gone.
			writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := s.conn.Write(writeCtx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				s.log.Warn("write failed", "flight_id", s.flightID, "error", err)
				s.closeWith(websocket.StatusInternalError, "write failed")
				return
			}
		}
	}
}

// ping writes a WebSocket ping and abandons the pong, which the client never
// sends. A ping that cannot be written is left to the next frame to find.
func (s *session) ping(ctx context.Context) {
	pingCtx, cancel := context.WithTimeout(ctx, pingWait)
	defer cancel()
	_ = s.conn.Ping(pingCtx)
}

// markReady releases the write loop. Called on the first inbound frame.
func (s *session) markReady() {
	s.readyOnce.Do(func() { close(s.ready) })
}

// closeNow drops the socket without the closing handshake, which a dead peer
// would never complete.
func (s *session) closeNow() {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.conn.CloseNow()
	})
}

func (s *session) closeWith(code websocket.StatusCode, reason string) {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.conn.Close(code, reason)
	})
}
