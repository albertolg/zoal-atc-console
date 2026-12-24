// Package flight answers "who is flying right now, and what are they tuned to".
//
// It is a projection and not an authority. The gateway publishes what an
// aircraft said; this reduces that stream into the small set of facts the rest
// of the console has to look up rather than replay: the radio a pilot is
// listening on, and where they were when they last spoke.
//
// # Connectedness is not stored here
//
// Whether a flight has a socket, on which instance, at which epoch, is read
// from the ownership lease every time it is asked for. A stored flag is only as
// good as the console that set it getting the chance to unset it, and a console
// killed outright never does — its flights would read as connected to an
// instance that no longer exists, on every other instance, until somebody
// noticed. A lease is held by something alive or it is not there at all.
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
// The client reports between one and five times a second while it is alive, so
// silence for this long means the report is not evidence of anything current.
// Transmitting to a frequency a pilot has left is worse than staying quiet:
// they do not hear it, and the console believes they did.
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

	// TurnsCaptured is the highest turn ordinal this console has taken in from
	// the aircraft. It advances where the audio is captured, which is minutes
	// ahead of where it is understood on a long transmission, and it is what
	// lets a controller tell a pilot who has not answered from one whose answer
	// is still being transcribed.
	//
	// It only ever goes up. Turns are delivered at least once and out of order
	// on recovery, so a later entry carrying a lower ordinal is an old one
	// arriving late rather than the aircraft un-saying something.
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
// This is an addressability gate and not a surveillance filter. A flight that
// fails it stays in the world picture and keeps affecting occupancy and
// conflict decisions; it just cannot be told anything.
//
// The pilot's own call is evidence too. Into Minneapolis the telemetry stopped
// for seventeen seconds and the pilot pressed "field in sight" on 119.3 in the
// middle of it; the reply, "cleared visual approach runway one seven", was
// dropped as not on the frequency the pilot had keyed up on a twentieth of a
// second earlier, and the arrival was never handed to Tower. A call counts
// only while no telemetry newer than it says otherwise.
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

// Paused is a pilot still connected whose reports have stopped for longer
// than freshness, but no longer than freshness and grace, and whose last
// word on the radio was this channel. That is a simulator paused or a client
// stalled, not a pilot who left. Into Ottawa on 27 November ACA252's
// telemetry stopped for sixteen seconds while their "readback correct" waited
// for the channel, and the reply was dropped as not on the frequency.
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
	// Filed resolves the callsign against the plan as well as the simulator.
	//
	// The strip outranks the sim. A callsign is what a controller and a pilot
	// agreed on when the plan was filed, so an aircraft whose simulator
	// reports its tail number while its plan says ACA123 is ACA123 on the
	// radio — and on a frequency with several pilots on it, being called the
	// wrong thing is the same as not being called at all.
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
		// The console holding it went without saying so, so the best available
		// answer for when the flight went is when it was last heard from.
		record.DisconnectedAt = record.ObservedAt
	}
	return record
}

// SessionEndedStream carries the pilot saying the journey is over.
//
// It lives here rather than with whoever publishes it because it is a fact
// about a flight and not about a panel: the panel is only the first thing that
// can say it. A gateway that one day learns to tell one journey from another
// would publish the same fact on the same stream, and everything reading it
// would already be reading it.
const (
	SessionEndedStream = "flight-session-ended"
	SessionEndedGroup  = "flight-session-readers"
)

// SessionEnded is that fact.
//
// Reason is for the record rather than for policy. A console identifies a
// flight by the plugin installation, so how it came to know a journey was over
// is the interesting part when somebody asks later why a clearance stopped
// existing.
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
// A channel only the console's own aircraft are on is worked as fast as its
// controllers decide, because nobody is listening to the voice: the time a
// sentence takes to say, the readback window and the wait for a quiet
// channel are all for a person. The moment a real pilot tunes in they apply
// again, and they stop when the last one leaves.
func Audible(records []Record, flightID string, channel contract.FrequencyHz, freshness time.Duration, now time.Time) bool {
	speaker := find(records, flightID)
	for _, record := range records {
		if !Simulated(record.ID) && record.Hears(speaker, channel, freshness, now) {
			return true
		}
	}
	return false
}
