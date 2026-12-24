package gateway

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// StreamExpirer is implemented by transports that can age out a logical stream
// nobody will read again. It is optional: a transport without it simply keeps
// the queue.
type StreamExpirer interface {
	ExpireStream(ctx context.Context, stream string, ttl time.Duration) error
}

// Config configures the aircraft leg.
type Config struct {
	// Console identifies this instance. It is stamped on every event and is
	// what an ownership lease is held by.
	Console string

	LeaseRenew        time.Duration
	TelemetryInterval time.Duration

	// ReconnectQuiet is how long a connection arriving for an installation
	// this instance already holds waits to hear from the one holding it. A
	// holder that says nothing in that time is the dead socket the aircraft
	// just redialled from, and the arrival takes its flight over.
	ReconnectQuiet time.Duration

	// Keepalive is how long a socket may go without the console writing to
	// it before the console sends a WebSocket ping. Not for liveness: the
	// client ignores pings and never answers one, and no pong is waited on.
	// It is traffic, so a router between the aircraft and the console does
	// not forget a socket on which neither side has anything to say. On 5
	// December a pilot whose simulator sent no telemetry was dropped every
	// 126 seconds, both ends at once, while the same pilot's sockets with
	// telemetry flowing lasted hours.
	Keepalive time.Duration

	// Occupancy, when set, is told a channel is in use from the moment a
	// pilot keys up until their transcript arrives, so an AI pilot waiting to
	// call does not key up over them (docs/architecture/traffic.md, "The
	// frequency"). It records what the aircraft did and decides nothing.
	Occupancy frequency.Occupancy

	// Handover, when set, lets a reconnect take its flight from a holder on
	// another console whose aircraft has gone quiet, as it already can from
	// one on this console.
	Handover Handover

	// Records, when set, keeps the record of every flight this console holds
	// from expiring, each time it renews their leases.
	Records FlightRecords

	// Now is overridable so tests do not have to sleep.
	Now func() time.Time
}

// Server accepts aircraft connections.
type Server struct {
	cfg    Config
	own    Ownership
	stream event.Stream
	turns  *turn.OpenTurns
	log    *slog.Logger

	nextConn atomic.Uint64
	healthy  atomic.Bool

	// stopping ends every socket's context when the console shuts down, and
	// serving is every socket still being served.
	stopping context.Context
	stopAll  context.CancelFunc
	serving  sync.WaitGroup

	mu      sync.Mutex
	held    map[string]heldFlight
	closing bool
}

// NewServer returns a gateway ready to serve the sockets the web layer
// accepts at Path.
func NewServer(own Ownership, turns *turn.OpenTurns, stream event.Stream, cfg Config, log *slog.Logger) (*Server, error) {
	if own == nil || stream == nil || turns == nil {
		return nil, errors.New("gateway: ownership, event stream and open turns are required")
	}
	if strings.TrimSpace(cfg.Console) == "" {
		return nil, errors.New("gateway: console instance identifier is required")
	}
	if log == nil {
		log = slog.Default()
	}
	if cfg.LeaseRenew <= 0 {
		cfg.LeaseRenew = DefaultLeaseRenew
	}
	if cfg.TelemetryInterval < 0 {
		cfg.TelemetryInterval = DefaultTelemetryInterval
	}
	if cfg.ReconnectQuiet <= 0 {
		cfg.ReconnectQuiet = DefaultReconnectQuiet
	}
	if cfg.Keepalive <= 0 {
		cfg.Keepalive = DefaultKeepalive
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	s := &Server{cfg: cfg, own: own, stream: stream, turns: turns, log: log, held: map[string]heldFlight{}}
	s.stopping, s.stopAll = context.WithCancel(context.Background())
	s.healthy.Store(true)
	return s, nil
}

// Run renews every lease this instance holds until the context ends: the
// gateway's heartbeat.
//
// Renewing them together rather than per-connection is deliberate. A console
// that has stopped making progress — deadlocked, paging, collecting garbage for
// twenty seconds — stops renewing everything at once, and every flight it held
// becomes claimable together. Piecemeal renewal would let a half-dead console
// keep some flights hostage.
func (s *Server) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.LeaseRenew)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.renew(ctx)
		}
	}
}

// Shutdown closes every socket this console holds and waits, until ctx ends,
// for each to publish its disconnection and give its lease up.
//
// An upgraded socket is not the HTTP server's any more, so its Shutdown never
// reaches one, and a console stopped for a rollout used to exit with its
// aircraft still connected: no disconnection, and a lease left to run out
// while the client redialled into the console replacing it. A socket closed
// here says it is going away; the client redials at once, and the flight is
// free for it.
func (s *Server) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.closing = true
	held := make([]heldFlight, 0, len(s.held))
	for _, flight := range s.held {
		held = append(held, flight)
	}
	s.mu.Unlock()
	s.healthy.Store(false)

	for _, flight := range held {
		flight.close("console shutting down")
	}
	// Anything not yet introduced has no lease to give up; its read ends.
	s.stopAll()

	done := make(chan struct{})
	go func() {
		s.serving.Wait()
		close(done)
	}()
	select {
	case <-done:
		s.log.Info("aircraft sockets closed for shutdown", "flights", len(held))
	case <-ctx.Done():
		s.log.Warn("shutdown did not wait for every aircraft socket", "flights", len(held), "error", ctx.Err())
	}
}

// Path is where the aircraft connects. It is spelled "plugin" because the
// shipped client compiles that path in. It is a client constant the console
// honours, and it goes no further than the router in internal/web.
const Path = "/plugin"

// Defaults for the ownership heartbeat and the position-report cadence.
const (
	// DefaultLeaseRenew must stay well under the lease TTL, or a console loses
	// flights it is still serving.
	DefaultLeaseRenew = 5 * time.Second
	// DefaultTelemetryInterval throttles what reaches the shared event fabric.
	// The client reports up to 5Hz per aircraft and the diagnostic journal
	// mirrors everything published, so full-rate ownship geometry belongs in a
	// surveillance projection rather than in an event stream every component
	// pays to read.
	DefaultTelemetryInterval = 500 * time.Millisecond
	// DefaultReconnectQuiet is three of the client's slowest telemetry
	// intervals: it reports at 1Hz in cruise, 2Hz in the terminal area and 5Hz
	// on the surface, so a live connection is heard from well inside it.
	DefaultReconnectQuiet = 3 * time.Second
	// reclaimRelease bounds the wait for a displaced connection to give its
	// lease up once its socket has been closed.
	reclaimRelease = 5 * time.Second
	// EgressLinger is how long an abandoned per-flight egress queue survives
	// after its socket goes away, so the keyspace does not grow without bound.
	EgressLinger = 30 * time.Minute
)

// Healthy reports whether shared state answered the last heartbeat. An
// unhealthy gateway refuses new aircraft but keeps serving the ones it holds.
func (s *Server) Healthy() bool { return s.healthy.Load() }

func (s *Server) renew(ctx context.Context) {
	s.mu.Lock()
	leases := make([]Lease, 0, len(s.held))
	for _, held := range s.held {
		leases = append(leases, held.lease)
	}
	s.mu.Unlock()

	renewCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	lost, err := s.own.Renew(renewCtx, leases...)
	if err != nil {
		s.healthy.Store(false)
		s.log.Warn("lease renewal failed", "flights", len(leases), "error", err)
		return
	}
	s.healthy.Store(true)
	s.recordHeard(renewCtx, lost)
	s.keepRecords(renewCtx, leases, lost)

	// A lease that moved on takes the socket with it. Continuing to write would
	// put two consoles on one pilot's frequency, which is the single thing this
	// whole mechanism exists to prevent, so the connection goes rather than the
	// fence. The client redials in a second and re-announces.
	for _, lease := range lost {
		s.mu.Lock()
		held, ok := s.held[lease.FlightID]
		s.mu.Unlock()
		if !ok || held.lease.Epoch != lease.Epoch {
			continue
		}
		s.log.Warn("lease lost, closing socket", "flight_id", lease.FlightID, "epoch", lease.Epoch)
		held.close("ownership lease lost")
	}
}

// keepRecords keeps the record of each flight whose lease was renewed.
func (s *Server) keepRecords(ctx context.Context, leases, lost []Lease) {
	if s.cfg.Records == nil {
		return
	}
	kept := make([]string, 0, len(leases))
	for _, lease := range leases {
		if !slices.Contains(lost, lease) {
			kept = append(kept, lease.FlightID)
		}
	}
	if len(kept) == 0 {
		return
	}
	if err := s.cfg.Records.Keep(ctx, kept...); err != nil {
		s.log.Warn("could not keep the flight records", "flights", len(kept), "error", err)
	}
}

// recordHeard writes down when each flight this console still holds last
// heard its aircraft, for a console that cannot hear it (Handover).
func (s *Server) recordHeard(ctx context.Context, lost []Lease) {
	if s.cfg.Handover == nil {
		return
	}
	gone := map[Lease]bool{}
	for _, lease := range lost {
		gone[lease] = true
	}
	s.mu.Lock()
	heard := make([]Heard, 0, len(s.held))
	for _, held := range s.held {
		if gone[held.lease] || held.heard == nil {
			continue
		}
		heard = append(heard, Heard{Lease: held.lease, At: time.Unix(0, held.heard.Load())})
	}
	s.mu.Unlock()
	if len(heard) == 0 {
		return
	}
	if err := s.cfg.Handover.RecordHeard(ctx, heard...); err != nil {
		s.log.Warn("could not record when aircraft were last heard", "flights", len(heard), "error", err)
	}
}

// Serve runs one aircraft's socket until it closes, once the web layer has
// accepted the upgrade. Everything the aircraft says is read here and nowhere
// else, and the socket is written only by this session's write loop.
func (s *Server) Serve(ctx context.Context, conn *websocket.Conn, remoteAddr string) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		_ = conn.Close(websocket.StatusGoingAway, "console shutting down")
		return
	}
	s.serving.Add(1)
	s.mu.Unlock()
	defer s.serving.Done()
	// The request's context outlives a shutdown, because the HTTP server no
	// longer owns an upgraded socket; this one ends with the console.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.stopping, cancel)()

	conn.SetReadLimit(ReadLimit)
	sess := newSession(conn, s.cfg.Keepalive, s.log)
	go sess.writeLoop(ctx)
	s.serve(ctx, sess, remoteAddr)
	sess.closeWith(websocket.StatusNormalClosure, "")
}

// serve runs one connection.
//
// Ownership cannot be claimed before the first frame, because until then there
// is no identity to claim. So the connection begins unowned, and nothing it says
// is published until it has introduced itself.
func (s *Server) serve(ctx context.Context, sess *session, remoteAddr string) {
	connectionID := s.cfg.Console + "-" + strconv.FormatUint(s.nextConn.Add(1), 10)

	// The egress pump starts once the aircraft has identified itself, but its
	// context is made here so there is exactly one place that cancels it,
	// whichever way this function returns.
	conn := &connection{server: s, sess: sess, connectionID: connectionID}
	defer conn.close(ctx)

	// The pump is stopped, and seen to stop, before close gives the lease up.
	// A reconnect claims the flight the moment it is released, and a pump
	// still reading the old connection's queue would take the new
	// connection's first frames, refuse them on the epoch fence, and leave
	// the greeting unacknowledged for the egress reclaim window.
	egressCtx, stopEgress := context.WithCancel(ctx)
	egressDone := make(chan struct{})
	pumping := false
	defer func() {
		stopEgress()
		if pumping {
			<-egressDone
		}
	}()

	for {
		typ, data, err := sess.conn.Read(ctx)
		if err != nil {
			conn.reason = closeReason(err)
			return
		}
		conn.heard.Store(time.Now().UnixNano())

		// Releasing the write loop here, rather than at accept, is what keeps a
		// frame from sharing a TCP segment with the handshake response.
		sess.markReady()

		if typ != websocket.MessageText {
			// The client only ever sends text. A binary frame is not fatal, but
			// it is not something the console knows how to read either.
			s.log.Debug("non-text frame ignored", "flight_id", sess.flightID, "bytes", len(data))
			continue
		}

		frame, err := wire.DecodeFromAircraft(data)
		if err != nil {
			s.log.Warn("undecodable frame", "flight_id", sess.flightID, "bytes", len(data), "error", err)
			continue
		}

		if !conn.claimed {
			if err := conn.open(ctx, frame, remoteAddr); err != nil {
				s.log.Error("claim failed", "remote_addr", remoteAddr, "error", err)
				sess.closeWith(websocket.StatusTryAgainLater, "could not take ownership")
				conn.reason = "claim failed"
				return
			}
			pumping = true
			go func() {
				defer close(egressDone)
				s.pumpEgress(egressCtx, sess, conn.identity)
			}()
		}

		conn.handle(ctx, frame)
	}
}

func (s *Server) publish(ctx context.Context, stream string, eventType event.Type, id string, at time.Time, payload any) {
	envelope, err := event.New(id, eventType, at, payload)
	if err != nil {
		s.log.Error("event not built", "event_type", eventType, "id", id, "error", err)
		return
	}
	if identified, ok := payload.(interface{ flightID() string }); ok {
		envelope.FlightID = identified.flightID()
	}
	if _, err := s.stream.Publish(ctx, stream, envelope); err != nil {
		s.log.Error("event not published", "event_type", eventType, "stream", stream, "error", err)
	}
}

// flightID lets publish stamp the envelope without every payload restating it.
func (i *Identity) flightID() string { return i.FlightID }

// closeReason summarises why the read loop ended, for the disconnect event. It
// is diagnostic text and nothing branches on it.
func closeReason(err error) string {
	if status := websocket.CloseStatus(err); status != -1 {
		return "closed: " + status.String()
	}
	return err.Error()
}
