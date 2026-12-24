// Package gateway is the console's aircraft leg: it terminates the WebSocket a
// shipped X-Plane client dials, claims exclusive ownership of the flight behind
// it, turns what the aircraft says into versioned internal events, and writes
// back whatever the rest of the console addressed to that flight.
//
// It decides nothing. No ATC policy, no interpretation, no phraseology. That
// asymmetry is deliberate and load-bearing: a WebSocket lives in exactly one
// process and no amount of shared state moves it, so the console holding a
// socket must be the only thing allowed to speak on it — but it must not be the
// only thing allowed to decide what to say. Everything a controller produces
// reaches the aircraft through the egress stream, including on the very instance
// that holds the socket.
//
// # The client is shipped
//
// The wire contract is not up for design. Where the console and the client
// disagree, the client is right. Three of its behaviours shape this package and
// are handled here rather than left to each call site:
//
//   - Nothing may be written before the aircraft has spoken. The client reads
//     its handshake response 512 bytes at a time and discards whatever followed
//     the blank line in that buffer, so a frame sharing a TCP segment with the
//     101 is silently eaten. session.markReady gates the write loop.
//   - The client never sends a ping and never answers one, so ping-based
//     liveness would time out a healthy aircraft. Liveness is the telemetry
//     cadence.
//   - Its JSON parser corrupts correct JSON in two ways, both handled in
//     internal/wire. Nothing here may call json.Marshal on a frame bound for an
//     aircraft.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Logical stream names. Ingress is facility-wide because its consumers are
// facility-wide jobs; egress is per flight because it has exactly one legitimate
// reader, the console instance holding that flight's socket.
const (
	PresenceStream  = "plugin-presence"
	TelemetryStream = "plugin-telemetry"
	DeliveryStream  = "delivery-result"
	WeatherStream   = "plugin-weather"
	PanelStream     = "plugin-panel"
	// ReadingStream is the aircraft's answers to dataref queries.
	ReadingStream = "plugin-reading"
	EgressGroup   = "plugin-egress-owner"
)

// EgressStream is the per-flight queue of frames waiting for a socket.
func EgressStream(flightID string) string { return "plugin-egress-" + flightID }

// ErrFlightOwned reports that another console instance already holds the flight.
// It is an ordinary outcome during a handover, not a fault.
var ErrFlightOwned = errors.New("gateway: flight is owned by another console")

// Lease is exclusive ownership of one flight's socket.
//
// Epoch increments on every claim and is what makes late work harmless. Without
// it, a transmission decided for a connection that has since dropped would be
// delivered on the next one, to a pilot who has since re-announced and is
// somewhere else.
type Lease struct {
	FlightID string `json:"flight_id"`
	Epoch    uint64 `json:"epoch"`
	Console  string `json:"console"`
}

// Ownership fences one flight to one console instance. The Redis adapter is the
// production implementation; the lease must be a compare-and-set claim with a
// TTL, never a stored flag, because a console killed outright never gets the
// chance to unset a flag.
type Ownership interface {
	Claim(ctx context.Context, flightID string) (Lease, error)
	// Renew refreshes every lease the caller holds and reports the ones it has
	// lost. A lost lease is not an error — another console legitimately took the
	// flight over — but it is urgent, because the caller is still holding a
	// socket it is no longer allowed to speak on.
	Renew(ctx context.Context, leases ...Lease) (lost []Lease, err error)
	Release(ctx context.Context, lease Lease) error
}

// Heard is when the console holding a lease last read a frame from the socket
// it covers.
type Heard struct {
	Lease Lease     `json:"lease"`
	At    time.Time `json:"at"`
}

// Handover lets a reconnect judge a holder on another console.
//
// A console can hear only the sockets it holds, so without this a flight held
// by another console is that console's until its lease runs out, however long
// ago its aircraft went quiet. A rollout stopped the console holding ACA252's
// socket on 2 December; the client redialled into the new one, found the
// flight still leased to the old, and became "#2" — and Delivery cleared "#2",
// so when that socket dropped the flight came back without its clearance and
// Departure would not vector it.
//
// Every holder writes down when it last heard its aircraft each time it
// renews. A reconnect that finds the flight held elsewhere, and its holder's
// aircraft quiet for longer than a live one ever is between two renewals,
// supersedes the lease: the epoch moves on, and the old holder's next renewal
// finds the lease lost and closes its socket, as it would for any takeover.
type Handover interface {
	RecordHeard(ctx context.Context, heard ...Heard) error
	// LastHeard is the flight's current lease and when its holder last heard
	// the aircraft; false where the flight is not held or its holder has not
	// said.
	LastHeard(ctx context.Context, flightID string) (Heard, bool, error)
	// Supersede takes the flight from the holder of silent, only while silent
	// is still its lease. ErrFlightOwned where it no longer is.
	Supersede(ctx context.Context, silent Lease) (Lease, error)
	// Holds reports whether lease is still its flight's lease. A console
	// superseded by another learns it here before its next renewal does.
	Holds(ctx context.Context, lease Lease) (bool, error)
}

// FlightRecords keeps what is known of a flight for as long as its socket is
// held, however long the aircraft says nothing.
//
// A paused simulator sends no telemetry over a socket that stays open. On 15
// December ACA4109's record aged out during such a silence. The next report
// began a new one without what the hello had declared, and with no reconnect
// to declare it again the pilot was sent no traffic for the rest of the flight.
type FlightRecords interface {
	// Keep puts off the expiry of each flight's record. One with no record is
	// left without.
	Keep(ctx context.Context, flightIDs ...string) error
}

// Identity is one connected aircraft as the rest of the console sees it.
//
// The three identities are deliberately separate. InstallationID is what the
// shipped protocol actually carries: it names a plugin installation, not a
// flight and not an airframe. FlightID is what ATC works, derived here for the
// duration of the migration. ConnectionID names one socket.
type Identity struct {
	FlightID       string `json:"flight_id"`
	InstallationID string `json:"installation_id,omitempty"`
	ConnectionID   string `json:"connection_id"`
	Epoch          uint64 `json:"epoch"`
	Console        string `json:"console"`
}

// Connected reports one aircraft arriving. Protocol and SimbriefID are absent
// for a client that sent no hello, which is legal: a client with no configured
// installation ID sends none at all, so the first frame of a connection may
// equally be telemetry or audio_start.
type Connected struct {
	Identity
	Protocol int `json:"protocol,omitempty"`
	// Capabilities are what the client declared it can do beyond the shipped
	// protocol, from its hello.
	Capabilities []string `json:"capabilities,omitempty"`
	// Language is the language the pilot chose to be answered in, from the
	// hello, as the client wrote it.
	Language   string    `json:"language,omitempty"`
	SimbriefID string    `json:"simbrief_id,omitempty"`
	RemoteAddr string    `json:"remote_addr,omitempty"`
	Anonymous  bool      `json:"anonymous"`
	At         time.Time `json:"at"`
}

// Disconnected reports the socket going away. Reason is diagnostic text, never
// a value anything branches on.
type Disconnected struct {
	Identity
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

// TelemetryReport is one ownship position report, verbatim from the aircraft.
//
// This is an observation, not a world picture: fusion, association and coasting
// belong to surveillance, which consumes this stream.
type TelemetryReport struct {
	Identity
	SessionID  string    `json:"session_id,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
	// SampledAt is when the report was true, on this console's clock: the
	// simulator's own clock mapped onto it (simclock.go), where ObservedAt is
	// when the gateway read it, network jitter and all. Drawing interpolates
	// on SampledAt (#1129); freshness and every fence stay on ObservedAt.
	// Additive: zero from a gateway that predates it.
	SampledAt time.Time               `json:"sampled_at,omitzero"`
	State     *wire.TelemetrySnapshot `json:"state"`
}

// PanelRequest is one action from the in-sim panel, attributed to the socket it
// arrived on.
//
// The frame carries no flight ID and this event supplies one, which is the only
// place that attribution is made. A panel therefore cannot ask about an
// aircraft that is not the one it is flying in, and nothing downstream has to
// check that it did not.
//
// Radio is stamped here for the same reason a push-to-talk turn's is: a pilot
// typing on Ground is on Ground when they press send, whatever they have retuned
// to by the time the words are understood. Epoch travels so an answer built by
// one console cannot be written to a connection that has since been replaced.
type PanelRequest struct {
	Identity
	Epoch      uint64            `json:"epoch"`
	SimbriefID string            `json:"simbrief_id,omitempty"`
	RequestID  uint64            `json:"request_id"`
	Action     string            `json:"action"`
	Payload    json.RawMessage   `json:"payload,omitempty"`
	Radio      turn.RadioCapture `json:"radio"`
	At         time.Time         `json:"at"`
}

// DeliveryResult reports what the aircraft did with a transmission.
//
// It is deferred on the client side: for a spoken reply the ack arrives when the
// estimated playback window elapses, not on receipt. A reply sent with
// generation zero is never acknowledged at all, so absence of a result is not
// evidence of failure unless a generation was set.
type DeliveryResult struct {
	Identity
	SessionID           string `json:"session_id,omitempty"`
	Generation          uint64 `json:"generation"`
	OK                  bool   `json:"ok"`
	AckBasis            string `json:"ack_basis,omitempty"`
	SpeechAPI           string `json:"speech_api,omitempty"`
	SpeechAPICalled     bool   `json:"speech_api_called"`
	EstimatedDurationMS uint64 `json:"estimated_duration_ms,omitempty"`
	// HeardID is set, with a zero generation, when what played was something
	// overheard that an AI aircraft waits on (wire.ATCReply.HeardID): it
	// answers a hearing, not a delivery.
	HeardID string    `json:"heard_id,omitempty"`
	At      time.Time `json:"at"`
}

// AircraftReading is the aircraft's answer to a telemetry_query: the query it
// answers and each dataref it could read. One it could not read, or that is
// not a single number, is absent.
type AircraftReading struct {
	Identity
	QueryID uint64             `json:"query_id"`
	Values  map[string]float64 `json:"values,omitempty"`
	At      time.Time          `json:"at"`
}

// radioAt freezes the transmit radio as it stood when PTT began.
//
// The shipped audio_start carries no frequency, so the freshest telemetry is
// stamped along with how stale it was. Certain is therefore always false here:
// an honest "this was inferred, and it was 340ms old" is the only claim this
// protocol revision supports, and routing must not quietly treat it as fact. The
// fix is an additive protocol revision in which the client captures the transmit
// COM and frequency at key-down.
func radioAt(state *wire.TelemetrySnapshot, observed, now time.Time) turn.RadioCapture {
	if state == nil || observed.IsZero() {
		return turn.RadioCapture{}
	}
	mhz, com := state.COM1FreqMHz, 1
	if state.ActiveCOM == 2 {
		mhz, com = state.COM2FreqMHz, 2
	}
	hz, err := frequency.FromMHz(mhz)
	if err != nil || hz == 0 {
		return turn.RadioCapture{}
	}
	age := max(now.Sub(observed), 0)
	return turn.RadioCapture{
		TransmitCOM:   com,
		FrequencyHz:   hz,
		ObservedAt:    observed,
		ObservedAgeMS: uint64(age.Milliseconds()),
		Certain:       false,
	}
}

// keyedRadio is the radio the aircraft itself read when the button went down.
// It is certain, which the console's own stamp never is: that is taken from the
// freshest telemetry, up to a second old and blind to a retune in between.
func keyedRadio(start *wire.AudioStart, now time.Time) (turn.RadioCapture, bool) {
	if start.FrequencyHz == 0 {
		return turn.RadioCapture{}, false
	}
	return turn.RadioCapture{
		TransmitCOM: start.TransmitCOM, FrequencyHz: contract.FrequencyHz(start.FrequencyHz),
		ObservedAt: now, Certain: true,
	}, true
}

// WeatherReport is the simulator's real-weather file as one aircraft saw it.
//
// It carries every station the sim knows rather than this aircraft's airport,
// so it is a report about the world that happened to arrive over one
// connection. Which aircraft sent it matters only for tracing it back.
type WeatherReport struct {
	Identity   Identity  `json:"identity"`
	ReportedAt time.Time `json:"reported_at"`
	Text       string    `json:"text"`
}
