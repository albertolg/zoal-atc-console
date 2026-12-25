// Package activation is every way a controller is woken up that is not a pilot
// speaking: its own timers coming due, coordination from another controller,
// and changes in the world. It turns each into the same kind of input a pilot's
// transcript becomes. The policy for all of it lives in the roles; this package
// is only the mechanics.
//
// The carriers live together because they share the same work: each needs to
// know which flight, which station and what the controller can see, assembled
// from the flight projection, the position directory and the fused picture.
package activation

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

const (
	// ConsumerGroup reads committed outcomes for the timers and coordination in
	// them. It is a second group on the streams the transmission worker
	// follows.
	ConsumerGroup = "activation-workers"
	// TelemetryGroup follows position reports, throttled into world changes.
	TelemetryGroup = "activation-observers"
)

// Flights supplies the flight facts every input carries.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
	// List is every flight the console knows, which a field-wide change is
	// put in front of.
	List(ctx context.Context) ([]flight.Record, error)
}

// Stations resolves the position a role works, from published facts: which
// channel a role has at a field, who owns the sky at a point, and how far a
// position reaches.
type Stations interface {
	// Resolve is the position working this role at this facility, preferring
	// the one the aircraft is tuned to where the field publishes several. A
	// role may address a flight only on its staffed frequency, so a station
	// resolved without the tuned frequency could be one that decides but cannot
	// speak.
	Resolve(ctx context.Context, facility string, role contract.Role, tunedTo contract.FrequencyHz) (contract.StationView, bool, error)
	Controller(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) (contract.StationView, bool, error)
	// Covering lists every position whose airspace contains a point, smallest
	// first. Controller answers the first of them.
	Covering(ctx context.Context, latitudeDeg, longitudeDeg, altitudeFt float64) ([]contract.StationView, error)
	// At lists the positions one airport publishes, which is where a handoff
	// naming one of them is found.
	At(ctx context.Context, facility string) ([]contract.StationView, error)
	// EnroutePosition is a centre's or oceanic position by its published ID,
	// on one of its channels, wherever the aircraft is.
	EnroutePosition(ctx context.Context, stationID string, channel contract.FrequencyHz) (contract.StationView, bool, error)
	// Reaches answers whether a named position works a channel where the
	// aircraft is.
	Reaches(ctx context.Context, stationID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error)
}

// Interest remembers which controllers have worked a flight, which decides who
// hears about a world change. It is derived from committed outcomes rather than
// declared: a role that has committed one holds state about the aircraft, and
// any other has nothing to observe.
type Interest interface {
	// Note records that this role worked this flight, with the facility and the
	// station (position) it was working from. An empty facility or station
	// leaves the last known one alone.
	Note(ctx context.Context, flightID string, role contract.Role, facility, stationID string) error
	Roles(ctx context.Context, flightID string) ([]contract.Role, error)
	// Facility is where this role was last working this flight from, which is
	// how a controller keeps hearing about an aircraft that has flown away from
	// its field.
	Facility(ctx context.Context, flightID string, role contract.Role) (string, bool, error)
	// Station is the position this role last worked this flight from.
	Station(ctx context.Context, flightID string, role contract.Role) (string, bool, error)
	// Forget drops who has been working this flight, when its session ends.
	Forget(ctx context.Context, flightID string) error
	// Handed records the position and channel together. Either can be empty
	// when the handoff names none.
	//
	// at is when the handoff was decided. A handoff decided before the one
	// already recorded is refused: outcomes are read through one consumer group
	// per role stream, so they can arrive out of order, and an older handoff
	// would send the pilot's calls back to a position they have left. Zero is
	// unfenced.
	Handed(ctx context.Context, flightID string, role contract.Role, stationID string, channel contract.FrequencyHz, at time.Time) error
	HandedContact(ctx context.Context, flightID string) (stationID string, channel contract.FrequencyHz, err error)
	// Awaiting and Answered record which role is waiting for a flight's
	// readback, and on which channel, so routing can give the readback to the
	// role that asked for it where two roles share that channel.
	Awaiting(ctx context.Context, flightID string, role contract.Role, channel contract.FrequencyHz) error
	Answered(ctx context.Context, flightID string, role contract.Role) error
}
