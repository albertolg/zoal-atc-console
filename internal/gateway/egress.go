package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Egress is one frame addressed to an aircraft.
//
// Frame is already encoded by internal/wire, because field order matters to the
// client's parser and must not change on the way out. The frame type is not
// repeated here: it is the first key inside the frame.
//
// Epoch is the ownership epoch the producer believed current. Zero means
// unfenced, which is correct for work that is still valid on whatever connection
// the aircraft happens to have next.
type Egress struct {
	FlightID string          `json:"flight_id"`
	Epoch    uint64          `json:"epoch,omitempty"`
	Frame    json.RawMessage `json:"frame"`
	// Uplink is what a transmission instructed, as data (contract/uplink.go),
	// for a cockpit the console flies itself. The socket pump never writes it:
	// a real pilot hears the words, and the shipped client has no such field.
	Uplink []contract.Element `json:"uplink,omitempty"`
	// Hearing names who else on the channel is to hear this first
	// (frequency.Hearings): a cockpit the console flies acknowledges it, and
	// acts on it, only once every real pilot listening has. The socket pump
	// never writes it either.
	Hearing string `json:"hearing,omitempty"`
	// Unheard is a transmission no real pilot can hear (flight.Audible): a
	// cockpit the console flies acknowledges it at once rather than after
	// the time it takes to say. The socket pump never writes it.
	Unheard bool `json:"unheard,omitempty"`
	// Heard is, on a position's menu, the generation of the transmission it
	// was decided after (atcruntime.MenuEvent.Heard), so a cockpit the console
	// flies knows whether those words are to be read back. The socket pump
	// never writes it.
	Heard uint64 `json:"heard,omitempty"`
}

const (
	egressBatch     = 32
	egressReadBlock = time.Second
	egressClaimIdle = 15 * time.Second
)

// NewEgressEnvelope addresses one frame to an aircraft.
//
// This is the only supported way to reach a pilot, and it is the same call on
// every instance, including the one holding the socket, so a controller can run
// on an instance that holds no sockets.
//
// The frame is encoded here, through internal/wire, because field order matters
// to the client's parser and encoding/json's HTML escaping corrupts text on the
// way through it.
//
// Epoch fences the work to one connection. Pass the epoch the aircraft was
// observed at for anything that stops being true when the pilot reconnects,
// such as a clearance or a readback correction. Pass zero only for work that is
// still correct on whatever connection comes next.
func NewEgressEnvelope(id string, occurredAt time.Time, flightID string, epoch uint64, frame wire.Frame) (event.Envelope, error) {
	return NewInstructionEnvelope(id, occurredAt, flightID, epoch, frame, nil)
}

// NewInstructionEnvelope is NewEgressEnvelope for a transmission that
// instructed something, carrying the elements it said for a cockpit the
// console flies itself (Egress.Uplink).
func NewInstructionEnvelope(id string, occurredAt time.Time, flightID string, epoch uint64, frame wire.Frame, uplink []contract.Element) (event.Envelope, error) {
	return NewAwaitedEnvelope(id, occurredAt, flightID, epoch, frame, uplink, "", false)
}

// NewAwaitedEnvelope is NewInstructionEnvelope for a transmission to a cockpit
// the console flies, which waits for the real pilots on the channel to hear it
// before it acts on it (Egress.Hearing, frequency.Hearings).
func NewAwaitedEnvelope(id string, occurredAt time.Time, flightID string, epoch uint64, frame wire.Frame, uplink []contract.Element, hearing string, unheard bool) (event.Envelope, error) {
	return egressEnvelope(id, occurredAt, frame, Egress{
		FlightID: flightID, Epoch: epoch, Uplink: uplink, Hearing: hearing, Unheard: unheard,
	})
}

// NewMenuEnvelope is NewEgressEnvelope for a position's menu, which holds on
// whatever connection comes next and says what the pilot had just heard
// (Egress.Heard).
func NewMenuEnvelope(id string, occurredAt time.Time, flightID string, frame wire.Frame, heard uint64) (event.Envelope, error) {
	return egressEnvelope(id, occurredAt, frame, Egress{FlightID: flightID, Heard: heard})
}

func egressEnvelope(id string, occurredAt time.Time, frame wire.Frame, egress Egress) (event.Envelope, error) {
	if strings.TrimSpace(egress.FlightID) == "" {
		return event.Envelope{}, fmt.Errorf("gateway: egress needs a flight")
	}
	if frame == nil {
		return event.Envelope{}, fmt.Errorf("gateway: egress needs a frame")
	}
	encoded, err := wire.Encode(frame)
	if err != nil {
		return event.Envelope{}, err
	}
	if len(encoded) > MaxFrameToAircraft {
		// Refused here because the client closes its connection on an oversized
		// frame, which would look like an unrelated disconnect.
		return event.Envelope{}, fmt.Errorf("gateway: %s frame is %d bytes, over the client's %d limit",
			frame.FrameType(), len(encoded), MaxFrameToAircraft)
	}
	egress.Frame = encoded
	envelope, err := event.New(id, event.TypePluginEgress, occurredAt, egress)
	if err != nil {
		return event.Envelope{}, err
	}
	envelope.FlightID = egress.FlightID
	return envelope, nil
}

// pumpEgress writes whatever the console addressed to this flight onto its
// socket. It is the only writer, because the ownership lease guarantees only one
// instance is running this loop for this flight.
//
// The queue is per flight and consumed from the beginning, so a decision
// published before this group existed is not skipped. The epoch, not the
// cursor, protects against acting on a stale backlog.
func (s *Server) pumpEgress(ctx context.Context, sess *session, id Identity) {
	stream := EgressStream(id.FlightID)
	if err := s.stream.EnsureGroup(ctx, stream, EgressGroup); err != nil {
		s.log.Error("egress group not created", "flight_id", id.FlightID, "error", err)
		return
	}

	for ctx.Err() == nil {
		// Reclaim first. A console that died holding this flight left entries
		// pending in the group, and this connection is now the only thing that
		// can deliver them.
		reclaimed, err := s.stream.ClaimStale(ctx, stream, EgressGroup, id.ConnectionID, egressClaimIdle, egressBatch)
		if err == nil {
			if !s.stillHeld(ctx, sess, id, stream, reclaimed) || !s.deliverAll(ctx, sess, id, stream, reclaimed) {
				return
			}
			var deliveries []event.Delivery
			deliveries, err = s.stream.ReadNew(ctx, stream, EgressGroup, id.ConnectionID, egressBatch, egressReadBlock)
			if err == nil {
				if !s.stillHeld(ctx, sess, id, stream, deliveries) || !s.deliverAll(ctx, sess, id, stream, deliveries) {
					return
				}
				continue
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.log.Warn("egress read failed", "flight_id", id.FlightID, "error", err)
	}
}

// Releaser gives entries a consumer will not deliver back to its group, as
// idle as a stale one, so the next consumer's reclaim takes them at once.
type Releaser interface {
	Release(ctx context.Context, stream, group, consumer string, idle time.Duration, entryIDs ...string) error
}

// stillHeld reports whether this connection's lease is still the flight's,
// before it delivers what it has just read. Where it is not, the entries go
// back to the group for the connection that holds the flight now, the socket
// is closed, and the pump stops.
//
// Every connection of a flight reads its queue in one group, and each entry
// goes to one reader. A connection superseded from another console (Handover)
// is told only by this console's next renewal, up to LeaseRenew later. Until
// then its pump could take the new connection's frames and either acknowledge
// them unsent at the epoch fence or write them to a dead socket. A lease that
// cannot be checked is taken as held.
func (s *Server) stillHeld(ctx context.Context, sess *session, id Identity, stream string, deliveries []event.Delivery) bool {
	if len(deliveries) == 0 || s.cfg.Handover == nil {
		return true
	}
	lease := Lease{FlightID: id.FlightID, Epoch: id.Epoch, Console: id.Console}
	held, err := s.cfg.Handover.Holds(ctx, lease)
	if err != nil || held {
		return true
	}
	ids := make([]string, len(deliveries))
	for i, delivery := range deliveries {
		ids[i] = delivery.EntryID
	}
	if releaser, ok := s.stream.(Releaser); ok {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := releaser.Release(releaseCtx, stream, EgressGroup, id.ConnectionID, egressClaimIdle, ids...); err != nil {
			s.log.Warn("egress not handed to the connection holding the flight now; it takes them after the claim lapses",
				"flight_id", id.FlightID, "entries", len(ids), "error", err)
		}
	}
	s.log.Warn("lease taken by another console, closing socket", "flight_id", id.FlightID,
		"epoch", id.Epoch, "handed_back", len(ids))
	sess.closeWith(websocket.StatusGoingAway, "ownership lease lost")
	return false
}

// deliverAll reports whether the pump should keep running. It stops only when
// the socket itself is gone; an entry it cannot use is acknowledged and
// forgotten rather than redelivered forever.
func (s *Server) deliverAll(ctx context.Context, sess *session, id Identity, stream string, deliveries []event.Delivery) bool {
	for _, delivery := range deliveries {
		out, err := usable(delivery.Event, id)
		if err != nil {
			s.log.Warn("egress entry discarded", "flight_id", id.FlightID,
				"entry_id", delivery.EntryID, "error", err)
			if errors.Is(err, errOtherConnection) {
				s.unheard(ctx, id, delivery, out)
			}
		} else if err := sess.enqueue(out.Frame); err != nil {
			// A full queue means the socket has stopped draining, and the
			// session has already closed it. The client redials.
			s.log.Warn("egress delivery stopped", "flight_id", id.FlightID, "error", err)
			return false
		}
		// Acknowledged once it is on the socket's queue, not once the pilot has
		// heard it. State that assumes the pilot heard it commits on the
		// delivery result, never on this.
		if err := s.stream.Ack(ctx, stream, EgressGroup, delivery.EntryID); err != nil {
			s.log.Warn("egress ack failed", "flight_id", id.FlightID, "entry_id", delivery.EntryID, "error", err)
		}
	}
	return true
}

// errOtherConnection is an entry fenced to a connection other than the one
// holding the socket.
var errOtherConnection = errors.New("gateway: fenced to another connection")

// ConnectionReplaced is the basis of a delivery result for a transmission the
// connection it was decided for did not live to hear.
const ConnectionReplaced = "connection_replaced"

// unheard reports a transmission fenced to another connection as not delivered,
// so the controller does not record it as said and wait for an acknowledgement
// that never comes. A cockpit acknowledges only a reply with a generation, so
// only such a reply is reported.
func (s *Server) unheard(ctx context.Context, id Identity, delivery event.Delivery, out Egress) {
	frame, err := wire.DecodeToAircraft(out.Frame)
	if err != nil {
		return
	}
	reply, ok := frame.(*wire.ATCReply)
	if !ok || reply.Generation == 0 {
		return
	}
	now := s.cfg.Now()
	s.publish(ctx, DeliveryStream, event.TypeDeliveryResult,
		"delivery-"+strconv.FormatUint(reply.Generation, 10)+":"+ConnectionReplaced+":"+delivery.EntryID, now,
		&DeliveryResult{
			FlightID: id.FlightID, InstallationID: id.InstallationID,
			ConnectionID: id.ConnectionID, Epoch: out.Epoch, Console: id.Console,
			SessionID: reply.SessionID, Generation: reply.Generation, OK: false, AckBasis: ConnectionReplaced, At: now,
		})
}

// usable validates one entry against the connection actually holding the
// socket. An entry fenced to another connection is returned with the error,
// so what it was can still be reported.
func usable(envelope event.Envelope, id Identity) (Egress, error) {
	if envelope.Type != event.TypePluginEgress {
		return Egress{}, fmt.Errorf("gateway: event type is %q, want %q", envelope.Type, event.TypePluginEgress)
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return Egress{}, event.UnsupportedSchema("gateway: egress", envelope.SchemaVersion)
	}
	var out Egress
	if err := json.Unmarshal(envelope.Payload, &out); err != nil {
		return Egress{}, fmt.Errorf("gateway: decode egress: %w", err)
	}
	if out.FlightID != "" && out.FlightID != id.FlightID {
		return Egress{}, fmt.Errorf("gateway: addressed to flight %q, this socket is %q", out.FlightID, id.FlightID)
	}
	// The fence: a transmission decided for a dropped connection must not be
	// read out on the next one.
	if out.Epoch != 0 && out.Epoch != id.Epoch {
		return out, fmt.Errorf("%w: produced at epoch %d, this connection is %d", errOtherConnection, out.Epoch, id.Epoch)
	}
	if len(out.Frame) == 0 {
		return Egress{}, fmt.Errorf("gateway: egress entry carries no frame")
	}
	return out, nil
}
