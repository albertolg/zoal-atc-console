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

// PilotStore is a Store that can read the real pilots' flights without reading
// the ones the console flies.
type PilotStore interface {
	ListPilots(ctx context.Context) ([]Record, error)
}

// ChannelStore is a Store that can read the flights on one channel without
// reading the rest: every flight tuned to it or keying it, and perhaps some
// that have left it.
type ChannelStore interface {
	ListOn(ctx context.Context, channel contract.FrequencyHz) ([]Record, error)
}

// Ownership reports which console instance holds a flight's socket. The
// gateway's lease store is the production implementation.
type Ownership interface {
	Holder(ctx context.Context, flightID string) (console string, epoch uint64, held bool)
	// Holders is Holder for many flights, read together. A flight nobody holds
	// is left out.
	Holders(ctx context.Context, flightIDs []string) (map[string]Holding, error)
}

// Holding is the console holding a flight's socket, and at which epoch.
type Holding struct {
	Console string
	Epoch   uint64
}

// Filed is what a pilot's flight plan says they are called. Optional: most
// aircraft in a simulator have filed nothing, and they are worked anyway.
type Filed interface {
	Callsign(ctx context.Context, flightID string) (string, bool, error)
	// Callsigns is Callsign for many flights, read together. A flight whose
	// plan names nothing, or cannot be read, is left out.
	Callsigns(ctx context.Context, flightIDs []string) (map[string]string, error)
}

// FiledFunc is a function answering what a flight's plan calls it.
type FiledFunc func(ctx context.Context, flightID string) (string, bool, error)

func (f FiledFunc) Callsign(ctx context.Context, flightID string) (string, bool, error) {
	return f(ctx, flightID)
}

func (f FiledFunc) Callsigns(ctx context.Context, flightIDs []string) (map[string]string, error) {
	callsigns := make(map[string]string, len(flightIDs))
	for _, id := range flightIDs {
		if callsign, found, err := f(ctx, id); err == nil && found {
			callsigns[id] = callsign
		}
	}
	return callsigns, nil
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
	console, epoch, held := f.ownership.Holder(ctx, flightID)
	record = withOwnership(record, Holding{Console: console, Epoch: epoch}, held)
	if f.filed != nil {
		if callsign, found, err := f.filed.Callsign(ctx, flightID); err == nil && found {
			record = named(record, callsign)
		}
	}
	return record, true, nil
}

// named prefers the filed callsign over the simulator's.
func named(record Record, filed string) Record {
	if filed = strings.TrimSpace(filed); filed != "" {
		record.Callsign = filed
	}
	return record
}

// List returns every flight the console has heard from, newest observation
// first.
//
// The leases and the plans are each read for all the flights at once. Read
// flight by flight, a list of the 250 flights at a busy O'Hare was some five
// hundred calls to Redis one after another, and every transmission and every
// acknowledgement waits for lists (docs/development/routing-and-delivery.md,
// "Acknowledging").
func (f *Flights) List(ctx context.Context) ([]Record, error) {
	records, err := f.store.List(ctx)
	if err != nil {
		return nil, err
	}
	return f.complete(ctx, records)
}

// Pilots is List without the aircraft the console flies itself, newest
// observation first.
//
// Most of what asks for the list asks about the people on it: whether one can
// hear a channel, where they are. With 450 AI aircraft and a dozen pilots, the
// whole list was read about 25 times a second, and those reads were some 40% of
// every command Redis was sent (docs/development/routing-and-delivery.md,
// "Acknowledging").
func (f *Flights) Pilots(ctx context.Context) ([]Record, error) {
	var records []Record
	var err error
	if store, ok := f.store.(PilotStore); ok {
		records, err = store.ListPilots(ctx)
	} else if records, err = f.store.List(ctx); err == nil {
		records = slices.DeleteFunc(records, func(r Record) bool { return Simulated(r.ID) })
	}
	if err != nil {
		return nil, err
	}
	return f.complete(ctx, records)
}

// Hearers is what Audible needs to answer for flightID: every real pilot, and
// flightID's own record where the console flies it.
func (f *Flights) Hearers(ctx context.Context, flightID string) ([]Record, error) {
	records, err := f.Pilots(ctx)
	if err != nil || !Simulated(flightID) {
		return records, err
	}
	speaker, found, err := f.Get(ctx, flightID)
	if err != nil {
		return nil, err
	}
	if found {
		records = append(records, speaker)
	}
	return records, nil
}

// On is what Listening needs to answer for flightID on channel: the flights on
// that channel, and flightID's own record. Some may have left the channel;
// Addressable says which have not.
//
// Every transmission goes to the others on its channel, and every line said is
// written to their records. Asking the whole list for that read every flight
// 13 times a second with 283 AI aircraft
// (docs/development/routing-and-delivery.md, "Acknowledging").
func (f *Flights) On(ctx context.Context, flightID string, channel contract.FrequencyHz) ([]Record, error) {
	store, ok := f.store.(ChannelStore)
	if !ok {
		return f.List(ctx)
	}
	records, err := store.ListOn(ctx, channel)
	if err != nil {
		return nil, err
	}
	if records, err = f.complete(ctx, records); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(records, func(r Record) bool { return r.ID == flightID }) {
		return records, nil
	}
	speaker, found, err := f.Get(ctx, flightID)
	if err != nil {
		return nil, err
	}
	if found {
		records = append(records, speaker)
	}
	return records, nil
}

// complete adds to records who holds each flight and what its plan calls it.
func (f *Flights) complete(ctx context.Context, records []Record) ([]Record, error) {
	if len(records) == 0 {
		return records, nil
	}
	ids := make([]string, len(records))
	for i := range records {
		ids[i] = records[i].ID
	}
	holders, err := f.ownership.Holders(ctx, ids)
	if err != nil {
		// Without the leases every flight would read as gone.
		return nil, err
	}
	var callsigns map[string]string
	if f.filed != nil {
		// A plan that cannot be read costs the filed callsign, never the flight.
		callsigns, _ = f.filed.Callsigns(ctx, ids)
	}
	for i, id := range ids {
		holding, held := holders[id]
		records[i] = named(withOwnership(records[i], holding, held), callsigns[id])
	}
	return records, nil
}

func withOwnership(record Record, holding Holding, held bool) Record {
	record.Connected = held
	if held {
		record.Console, record.Epoch = holding.Console, holding.Epoch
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
