// Package flight answers "who is flying right now, and what are they tuned to".
//
// It is a projection and not an authority: it reduces what the gateway
// publishes to the few facts the rest of the console looks up, such as the
// radio a pilot is listening on and where they last reported.
//
// # Connectedness is not stored here
//
// Whether a flight has a socket, on which instance and at which epoch, is read
// from the ownership lease every time it is asked for. A console killed
// outright never clears a stored flag, so its flights would read as connected
// to an instance that no longer exists. A lease lapses with its holder.
package flight

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// DefaultFreshness is how recently an aircraft must have reported a radio for
// the console to treat it as addressable there.
//
// The client reports between one and five times a second, so after this long
// the last report says nothing about the present. Transmitting to a frequency
// a pilot has left is worse than staying quiet: they do not hear it, and the
// console believes they did.
const DefaultFreshness = 10 * time.Second

// Record is the projected picture of one flight, joined with live ownership.
type Record struct {
	ID             string `json:"id"`
	InstallationID string `json:"installation_id,omitempty"`
	Callsign       string `json:"callsign,omitempty"`
	AircraftType   string `json:"aircraft_type,omitempty"`
	ModeS          int    `json:"mode_s,omitempty"`

	// Console, Epoch and Connected come from the lease, never from storage.
	Console   string `json:"console,omitempty"`
	Epoch     uint64 `json:"epoch,omitempty"`
	Connected bool   `json:"connected"`

	ActiveFrequencyHz contract.FrequencyHz   `json:"active_frequency_hz,omitempty"`
	Ownship           contract.AircraftState `json:"ownship"`
	AirportID         string                 `json:"airport_id,omitempty"`

	ObservedAt     time.Time `json:"observed_at"`
	ConnectedAt    time.Time `json:"connected_at"`
	DisconnectedAt time.Time `json:"disconnected_at"`

	// TurnsCaptured is the highest turn ordinal taken in from the aircraft. A
	// controller compares it with what it has handled to tell a pilot who has
	// not answered from one whose answer is still on its way.
	//
	// It only goes up. Turns are delivered at least once and can arrive out of
	// order, so a lower ordinal is an old entry arriving late.
	TurnsCaptured uint64 `json:"turns_captured,omitempty"`

	// KeyedHz and KeyedAt are the channel the pilot last transmitted on and
	// when, as the cockpit read its own radio at the button: a certain fact,
	// unlike the frequency a later telemetry frame happens to carry. A pilot
	// who has just called on a channel is listening on it, whether or not a
	// telemetry frame has arrived since.
	KeyedHz contract.FrequencyHz `json:"keyed_hz,omitempty"`
	KeyedAt time.Time            `json:"keyed_at,omitzero"`

	// Capabilities are what the connected client declared in its hello.
	Capabilities []string `json:"capabilities,omitempty"`
	// Language is the language the pilot chose to be answered in, from the
	// hello. Empty is English.
	Language contract.Language `json:"language,omitempty"`
}

// Can reports whether the connected client declared a capability.
func (r *Record) Can(capability string) bool {
	return slices.Contains(r.Capabilities, capability)
}

// Addressable reports whether this flight can be spoken to on a channel right
// now: it has a live socket somewhere, and it was recently observed listening
// there.
//
// This gates who can be addressed and is not a surveillance filter. A flight
// that fails it stays in the world picture and keeps affecting occupancy and
// conflict decisions.
//
// The pilot's own call is evidence too, because telemetry can stall while a
// pilot is still transmitting. It counts only until newer telemetry arrives.
func (r *Record) Addressable(channel contract.FrequencyHz, freshness time.Duration, now time.Time) bool {
	if !r.Connected || channel == 0 {
		return false
	}
	if freshness <= 0 {
		freshness = DefaultFreshness
	}
	fresh := func(at time.Time) bool { return !at.IsZero() && now.Sub(at) <= freshness }
	if r.ActiveFrequencyHz == channel && fresh(r.ObservedAt) {
		return true
	}
	return r.KeyedHz == channel && fresh(r.KeyedAt) && !r.ObservedAt.After(r.KeyedAt)
}

// Paused is a pilot still connected whose reports have stopped for longer than
// freshness, but no longer than freshness and grace, and whose last known
// channel was this one. That is a simulator paused or a client stalled, not a
// pilot who left, so a reply to them is worth holding.
func (r *Record) Paused(channel contract.FrequencyHz, freshness, grace time.Duration, now time.Time) bool {
	if !r.Connected || channel == 0 || r.Addressable(channel, freshness, now) {
		return false
	}
	if freshness <= 0 {
		freshness = DefaultFreshness
	}
	last, tuned := r.ObservedAt, r.ActiveFrequencyHz
	if r.KeyedAt.After(last) {
		last, tuned = r.KeyedAt, r.KeyedHz
	}
	return tuned == channel && !last.IsZero() && now.Sub(last) <= freshness+grace
}

// Keyed is the radio a pilot transmitted on, read in the cockpit when the
// button went down. Zero is a turn whose radio is not certain.
type Keyed struct {
	FrequencyHz contract.FrequencyHz
	At          time.Time
}

// Observation is what one position report contributes to the projection.
type Observation struct {
	FlightID          string
	Callsign          string
	AircraftType      string
	ModeS             int
	ActiveFrequencyHz contract.FrequencyHz
	Ownship           contract.AircraftState
	AirportID         string
	ObservedAt        time.Time
}

// Store holds the projected facts. Implementations must ignore an observation
// older than the one they already hold: presence and telemetry are separate
// streams with separate consumers, and nothing orders them against each other.
type Store interface {
	// Opened records a connection made. It, Closed and Capable are about the
	// connection given the ownership epoch named, and are ignored once a newer
	// connection's have been recorded: presence arrives at least once and,
	// across consoles, in any order. Epoch zero is unfenced.
	Opened(ctx context.Context, flightID, installationID string, epoch uint64, at time.Time) error
	Observe(ctx context.Context, observation Observation) error
	Closed(ctx context.Context, flightID string, epoch uint64, at time.Time) error
	// Captured records that a turn was taken in from the aircraft. It fences on
	// the ordinal rather than overwriting, because these arrive at least once
	// and can arrive late. A certain radio on the turn is kept as Keyed,
	// newest first.
	Captured(ctx context.Context, flightID string, ordinal uint64, keyed Keyed) error
	// Capable records what the connected client declared it can do, and the
	// language its pilot chose to be answered in.
	Capable(ctx context.Context, flightID string, epoch uint64, capabilities []string, language contract.Language) error
	Load(ctx context.Context, flightID string) (Record, bool, error)
	List(ctx context.Context) ([]Record, error)
}

// Ownership reports which console instance holds a flight's socket. The
// gateway's lease store is the production implementation.
type Ownership interface {
	Holder(ctx context.Context, flightID string) (console string, epoch uint64, held bool)
}

// Filed is what a pilot's flight plan says they are called. Optional: most
// aircraft in a simulator have filed nothing, and they are worked anyway.
type Filed interface {
	Callsign(ctx context.Context, flightID string) (string, bool, error)
}

// FiledFunc is a function answering what a flight's plan calls it.
type FiledFunc func(ctx context.Context, flightID string) (string, bool, error)

func (f FiledFunc) Callsign(ctx context.Context, flightID string) (string, bool, error) {
	return f(ctx, flightID)
}

// FlightsConfig is what the read side may be given beside its store and
// the ownership lease.
type FlightsConfig struct {
	// Filed resolves the callsign from the plan, which outranks the
	// simulator's: a flight filed as ACA123 is ACA123 on the radio even when
	// its simulator reports a tail number.
	Filed Filed
}

// Flights is the read side: projected facts joined with live ownership.
type Flights struct {
	store     Store
	ownership Ownership
	filed     Filed
}

func New(store Store, ownership Ownership, cfg FlightsConfig) *Flights {
	return &Flights{store: store, ownership: ownership, filed: cfg.Filed}
}

// Get returns one flight, or reports that nothing has ever been heard from it.
func (f *Flights) Get(ctx context.Context, flightID string) (Record, bool, error) {
	record, found, err := f.store.Load(ctx, flightID)
	if err != nil || !found {
		return Record{}, found, err
	}
	return f.named(ctx, f.withOwnership(ctx, record)), true, nil
}

// named prefers the filed callsign over the simulator's.
func (f *Flights) named(ctx context.Context, record Record) Record {
	if f.filed == nil {
		return record
	}
	callsign, found, err := f.filed.Callsign(ctx, record.ID)
	if err != nil || !found || strings.TrimSpace(callsign) == "" {
		return record
	}
	record.Callsign = strings.TrimSpace(callsign)
	return record
}

// List returns every flight the console has heard from, newest observation
// first.
func (f *Flights) List(ctx context.Context) ([]Record, error) {
	records, err := f.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range records {
		records[i] = f.named(ctx, f.withOwnership(ctx, records[i]))
	}
	return records, nil
}

func (f *Flights) withOwnership(ctx context.Context, record Record) Record {
	console, epoch, held := f.ownership.Holder(ctx, record.ID)
	record.Connected = held
	if held {
		record.Console, record.Epoch = console, epoch
		return record
	}
	record.Console, record.Epoch = "", 0
	if record.DisconnectedAt.IsZero() {
		// The console holding it went without saying so, so the best answer
		// for when is the last report.
		record.DisconnectedAt = record.ObservedAt
	}
	return record
}

// SessionEndedStream carries the pilot saying the journey is over. It is
// declared here rather than with its publisher because it is a fact about a
// flight, and any component that learns of it may publish it.
const (
	SessionEndedStream = "flight-session-ended"
	SessionEndedGroup  = "flight-session-readers"
)

// SessionEnded is that fact. Reason is for the record and drives no policy: it
// says how the console came to know, for whoever later asks why a clearance
// stopped existing.
type SessionEnded struct {
	FlightID string    `json:"flight_id"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
}

// SimulatedPrefix begins the flight ID of every aircraft the console flies
// itself (internal/aipilot): a fact about who is flying, so the picture can mark
// them for the dashboard without depending on the cockpit that flies them.
const SimulatedPrefix = "ai:"

// Simulated is whether a flight ID is one the console flies itself.
func Simulated(flightID string) bool { return strings.HasPrefix(flightID, SimulatedPrefix) }

// Audible is whether a real pilot can hear what is said on channel to or by
// flightID now: one of records that is not an aircraft the console flies and
// hears it (Hears). flightID itself counts, where it is a real pilot.
//
// Speaking time, the readback window and the wait for a quiet channel are all
// for a person listening, so a channel only the console's own aircraft are on
// is worked without them.
func Audible(records []Record, flightID string, channel contract.FrequencyHz, freshness time.Duration, now time.Time) bool {
	speaker := find(records, flightID)
	for _, record := range records {
		if !Simulated(record.ID) && record.Hears(speaker, channel, freshness, now) {
			return true
		}
	}
	return false
}
