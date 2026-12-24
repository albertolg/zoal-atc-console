package gateway

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// connection is the per-socket state the read loop carries: who this is, and
// what it last said. It is process-local by necessity; everything durable about
// the flight is an event.
type connection struct {
	server       *Server
	sess         *session
	connectionID string
	// keyedOn is the channel this pilot's button is down on, 0 when up.
	keyedOn contract.FrequencyHz

	// heard is when this socket last delivered a frame. It is the only sign a
	// connection is alive: the client never pings, and a socket whose far end
	// has gone can sit half-open behind the load balancer for minutes.
	heard atomic.Int64

	claimed  bool
	lease    Lease
	identity Identity
	reason   string

	// The freshest position report, kept so a push-to-talk turn can be stamped
	// with the radio as it stood when the pilot keyed up.
	// The SimBrief identity the pilot arrived with. Kept because a panel asking
	// to refresh its flight plan without naming an ID means "the one I told you
	// about", and a console setting is not an answer to that: a facility has as
	// many answers as it has pilots connected.
	simbriefID string
	// capabilities are what the client declared in its hello.
	capabilities []string

	state      *wire.TelemetrySnapshot
	stateAt    time.Time
	publishedA time.Time
	// clock maps the simulator's clock onto this console's, from every frame
	// this socket delivers (simclock.go).
	clock simClock
	turns map[uint64]string
}

// open claims the flight named by the first frame.
//
// A client with an installation ID says so in a hello; one without sends no
// hello at all and is claimed under an identity of its own, so two anonymous
// aircraft are never merged into one flight.
func (c *connection) open(ctx context.Context, frame wire.Frame, remoteAddr string) error {
	s := c.server
	var (
		installationID string
		protocol       int
		simbriefID     string
		capabilities   []string
		language       string
	)
	if hello, ok := frame.(*wire.Hello); ok {
		installationID, protocol, simbriefID = hello.ClientID, hello.Protocol, hello.SimbriefID
		capabilities, language = hello.Capabilities, hello.Language
	}

	lease, err := s.claim(ctx, installationID, c.connectionID, time.Unix(0, c.heard.Load()))
	if err != nil {
		return err
	}

	c.claimed = true
	c.lease = lease
	c.turns = map[uint64]string{}
	c.identity = Identity{
		FlightID: lease.FlightID, InstallationID: installationID,
		ConnectionID: c.connectionID, Epoch: lease.Epoch, Console: s.cfg.Console,
	}
	c.sess.flightID = lease.FlightID
	c.simbriefID = simbriefID
	c.capabilities = capabilities

	// Its silence starts now, not at its hello. While it waited in claim
	// nothing read from it, so whatever it sent since is still unread: the
	// hello says when it arrived, not how long it has been quiet. Counted from
	// the hello, a redial that had just won the flight from a dead socket was
	// already "silent" to the other redial that lost that race and asked
	// again, which dropped it — the live socket, reporting every second — and
	// kept the flight on the one the client had abandoned.
	c.heard.Store(time.Now().UnixNano())

	s.mu.Lock()
	s.held[lease.FlightID] = heldFlight{
		lease: lease, installationID: installationID, heard: &c.heard,
		close: c.evict, drop: c.sess.closeNow,
	}
	s.mu.Unlock()
	if s.cfg.Handover != nil {
		// Said now rather than at the next renewal, so a console asked about
		// this flight in the meantime has an answer.
		if err := s.cfg.Handover.RecordHeard(ctx, Heard{Lease: lease, At: time.Now()}); err != nil {
			s.log.Warn("could not record when the aircraft was last heard", "flight_id", lease.FlightID, "error", err)
		}
	}

	now := s.cfg.Now()
	s.publish(ctx, PresenceStream, event.TypePluginConnected, c.eventID("connected"), now, Connected{
		Identity: c.identity, Protocol: protocol, Capabilities: capabilities, Language: language, SimbriefID: simbriefID,
		RemoteAddr: remoteAddr, Anonymous: installationID == "", At: now,
	})
	s.log.Info("aircraft connected", "flight_id", lease.FlightID,
		"installation_id", installationID, "epoch", lease.Epoch, "remote_addr", remoteAddr)
	c.greet(ctx, now)
	return nil
}

// greet tells a newly connected aircraft that something is on the other end.
//
// The client learns the console is there by receiving a frame from it and by no
// other means: its panel bridge marks itself connected on any frame that
// arrives, and until that happens it refuses everything the pilot does in the
// panel locally, without asking. A console that speaks only when spoken to
// therefore leaves a pilot unable to type until they have first spoken — which
// is a deadlock for exactly the pilot the typing is for.
//
// So one frame, once, after the aircraft's first: the handshake rule forbids
// writing before that, because the client reads its upgrade response 512 bytes
// at a time and eats whatever shared the segment.
func (c *connection) greet(ctx context.Context, now time.Time) {
	s := c.server
	hello, err := json.Marshal(map[string]any{
		"console": s.cfg.Console, "connectedAt": now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return
	}
	envelope, err := NewEgressEnvelope(c.eventID("greeting"), now,
		c.identity.FlightID, c.lease.Epoch, wire.NewGUIEvent("status", hello))
	if err != nil {
		s.log.Error("greeting not built", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	if _, err := s.stream.Publish(ctx, EgressStream(c.identity.FlightID), envelope); err != nil {
		// Not fatal to the connection. The pilot can still speak, and the panel
		// will mark itself connected as soon as any other frame arrives.
		s.log.Warn("greeting not published", "flight_id", c.identity.FlightID, "error", err)
	}
}

// evict drops this connection from outside its own read loop, which is how the
// heartbeat gives up a flight whose lease has moved on. Closing the socket ends
// the read, and the connection unwinds through close like any other disconnect.
func (c *connection) evict(reason string) {
	c.sess.closeWith(websocket.StatusGoingAway, reason)
}

// close releases the flight when the socket goes away.
func (c *connection) close(ctx context.Context) {
	if !c.claimed {
		return
	}
	s := c.server

	s.mu.Lock()
	delete(s.held, c.lease.FlightID)
	s.mu.Unlock()

	// Anything half-recorded when the socket dropped is abandoned rather than
	// transcribed: a truncated turn is not what the pilot said.
	for _, turnID := range c.turns {
		s.turns.Cancel(turnID)
	}
	// A pilot whose socket dropped with the button down is not still talking:
	// the channel is given back now rather than when the claim runs out.
	c.unkeyed()

	// The socket is already gone, so the request context usually is too.
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	now := s.cfg.Now()
	s.publish(releaseCtx, PresenceStream, event.TypePluginDisconnected, c.eventID("disconnected"), now, Disconnected{
		Identity: c.identity, Reason: c.reason, At: now,
	})
	if err := s.own.Release(releaseCtx, c.lease); err != nil {
		s.log.Warn("lease release failed", "flight_id", c.lease.FlightID, "error", err)
	}
	if expirer, ok := s.stream.(StreamExpirer); ok {
		_ = expirer.ExpireStream(releaseCtx, EgressStream(c.lease.FlightID), EgressLinger)
	}
	s.log.Info("aircraft disconnected", "flight_id", c.lease.FlightID,
		"epoch", c.lease.Epoch, "reason", c.reason)
}

// handle turns one decoded frame into whatever the rest of the console needs.
func (c *connection) handle(ctx context.Context, frame wire.Frame) {
	s := c.server
	now := s.cfg.Now()

	switch v := frame.(type) {
	case *wire.Telemetry:
		if v.State == nil {
			return
		}
		c.state, c.stateAt = v.State, now
		sampled := c.clock.stamp(v.State.NowSecs, now)
		if now.Sub(c.publishedA) < s.cfg.TelemetryInterval {
			return
		}
		c.publishedA = now
		s.publish(ctx, TelemetryStream, event.TypePluginTelemetry,
			c.eventID("telemetry-"+strconv.FormatInt(now.UnixMilli(), 10)), now,
			TelemetryReport{Identity: c.identity, SessionID: v.SessionID, ObservedAt: now, SampledAt: sampled,
				State: v.State})

	case *wire.AudioStart:
		c.beginTurn(v, now)

	case *wire.AudioChunk:
		// An older client uploading its recording. Nothing here keeps audio:
		// the aircraft transcribes, and audio_end says why this one was not.

	case *wire.AudioEnd:
		c.refuseAudio(ctx, v, now)

	case *wire.Transcript:
		c.transcribedTurn(ctx, v, now)

	case *wire.AudioCancel:
		if turnID, ok := c.turns[v.Sequence]; ok {
			delete(c.turns, v.Sequence)
			s.turns.Cancel(turnID)
		}
		c.unkeyed()

	case *wire.SpeakAck:
		id := "delivery-" + strconv.FormatUint(v.Generation, 10)
		if v.Generation == 0 {
			if v.HeardID == "" {
				return
			}
			// Something overheard has played here (#1135).
			id = "heard-" + v.HeardID
		}
		s.publish(ctx, DeliveryStream, event.TypeDeliveryResult,
			c.eventID(id), now,
			DeliveryResult{
				Identity: c.identity, SessionID: v.SessionID, Generation: v.Generation,
				OK: v.OK, AckBasis: v.AckBasis, SpeechAPI: v.SpeechAPI,
				SpeechAPICalled: v.SpeechAPICalled, EstimatedDurationMS: v.EstimatedDurationMS,
				HeardID: v.HeardID, At: now,
			})

	case *wire.GUIRequest:
		c.panelAsked(ctx, v.RequestID, v.Action, v.Payload, now)

	case *wire.GUISubscribe:
		// One request and therefore one answer, whatever the topics are.
		//
		// The client correlates by request ID and settles the subscribe on the
		// first response carrying it, so answering per topic would settle it on
		// whichever arrived first and orphan the rest. And the topics are
		// subscription names — "flight", "facility" — not actions, so treating
		// them as actions refused the subscribe and left the panel believing
		// the console was not there.
		topics, err := json.Marshal(map[string][]string{"topics": v.Topics})
		if err != nil {
			topics = nil
		}
		c.panelAsked(ctx, v.RequestID, ActionSubscribe, topics, now)

	case *wire.WeatherMETAR:
		// The whole real-weather file, every station the simulator knows. It
		// arrives on airport change and then every ten minutes, so it is
		// republished as it comes and deduplicated downstream by observation
		// time rather than throttled here.
		if strings.TrimSpace(v.Text) == "" {
			return
		}
		s.publish(ctx, WeatherStream, event.TypeWeatherReported,
			c.eventID("weather-"+strconv.FormatInt(now.UnixMilli(), 10)), now,
			WeatherReport{Identity: c.identity, ReportedAt: now, Text: v.Text})

	case *wire.TelemetryQueryResult:
		// A controller asked the aircraft to read something it does not
		// stream; the transmission worker returns it to that controller.
		s.publish(ctx, ReadingStream, event.TypeAircraftReading,
			c.eventID("reading-"+strconv.FormatUint(v.QueryID, 10)), now,
			AircraftReading{Identity: c.identity, QueryID: v.QueryID, Values: v.Values, At: now})

	default:
		// Hello and navdata offers have no consumer in this slice. They are
		// decoded and acknowledged as understood rather than published to a
		// stream nothing reads.
		s.log.Debug("frame not routed", "flight_id", c.identity.FlightID, "frame_type", frame.FrameType())
	}
}

// ActionSubscribe is the panel asking for everything at once. It is not one of
// the actions the page can name — it arrives as its own frame — and it is given
// an action name here so that everything below this point handles one shape.
const ActionSubscribe = "subscribe"

// panelAsked publishes one panel action for whoever is hosting the panel
// component to answer.
//
// The gateway answers none of them itself. A comm log is a projection of what
// this facility said, a flight plan comes from outside the process entirely,
// and neither is something the leg holding a socket should be deciding — the
// answer comes back over the egress stream like every other thing bound for a
// pilot, including when this same instance produced it.
func (c *connection) panelAsked(ctx context.Context, requestID uint64, action string,
	payload json.RawMessage, now time.Time) {
	s := c.server
	if strings.TrimSpace(action) == "" {
		return
	}
	s.publish(ctx, PanelStream, event.TypePanelRequest,
		c.eventID("panel-"+strconv.FormatUint(requestID, 10)+"-"+action), now,
		PanelRequest{
			Identity: c.identity, Epoch: c.lease.Epoch, SimbriefID: c.simbriefID,
			RequestID: requestID, Action: action, Payload: payload,
			Radio: radioAt(c.state, c.stateAt, now), At: now,
		})
}

func (c *connection) eventID(suffix string) string {
	return c.connectionID + ":" + suffix
}
