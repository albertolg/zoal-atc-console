// Package activation is every way a controller is woken up that is not a pilot
// speaking.
//
// Seven controllers already schedule their own timers, address each other, and
// watch the world; nothing carried any of it. A crossing Ground asked Tower for
// reached nobody, a runway Tower gave an aircraft was never given back because
// nothing told Tower it was airborne, and a readback nobody made was never
// asked about again. The policy for all of it lives in the roles and is tested
// there. This is the mechanics: the same input a pilot's voice becomes, built
// from something else.
//
// The three carriers live together because they are one capability and share
// one hard part. Firing a timer, delivering a coordination effect and reporting
// a world change all need what a transcript needs — which flight, which
// station, and what the controller can see — and assembling that from the
// flight projection, the position directory and the fused picture is most of
// the work in each of them.
package activation

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

const (
	// ConsumerGroup reads committed outcomes. It is a second group on the same
	// streams the transmission worker follows: what it takes from them is not
	// what goes to a pilot but what the controller asked to happen next.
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
	// the one the aircraft is tuned to where the field publishes several.
	//
	// The frequency is passed because the alternative is answering with a
	// station the aircraft cannot hear: a role may address a flight only when
	// the radio fact matches its staffed frequency, so a station resolved
	// without that fact produces a controller that decides correctly and then
	// cannot speak.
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

// Interest remembers which controllers have worked a flight.
//
// It is what decides who hears about a world change, and it is deliberately
// derived from what the controllers themselves did rather than declared
// anywhere: a role that has committed an outcome for this aircraft is a role
// with state about it, and a role that never has has nothing to observe.
type Interest interface {
	// Note records that this role worked this flight, and the facility it was
	// working from. An empty facility records the interest and leaves the last
	// known one alone: a role that acted with no station behind it has not
	// moved anywhere.
	// The station is the position it was working from, which is who has the
	// aircraft for that role: empty leaves the last one alone.
	Note(ctx context.Context, flightID string, role contract.Role, facility, stationID string) error
	Roles(ctx context.Context, flightID string) ([]contract.Role, error)
	// Facility is where this role was last working this flight from, which is
	// how a controller keeps hearing about an aircraft that has flown off its
	// own field's plate.
	Facility(ctx context.Context, flightID string, role contract.Role) (string, bool, error)
	// Station is the position this role last worked this flight from.
	Station(ctx context.Context, flightID string, role contract.Role) (string, bool, error)
	// Forget drops who has been working this flight, when its session ends.
	Forget(ctx context.Context, flightID string) error
	// Handed records the position and channel together. Either can be empty
	// when the handoff names none.
	//
	// at is when the handoff was decided. A handoff decided before the one
	// already recorded is refused: outcomes are read through consumer
	// groups, one per role, and Tower's handoff to Departure read after
	// Departure's to Center sent the pilot's calls back to a position they
	// had left. Zero is unfenced.
	Handed(ctx context.Context, flightID string, role contract.Role, stationID string, channel contract.FrequencyHz, at time.Time) error
	HandedContact(ctx context.Context, flightID string) (stationID string, channel contract.FrequencyHz, err error)
	// Awaiting and Answered record which role is waiting for a flight's
	// readback, and on which channel, so routing can give the readback to the
	// role that asked for it where two roles share that channel.
	Awaiting(ctx context.Context, flightID string, role contract.Role, channel contract.FrequencyHz) error
	Answered(ctx context.Context, flightID string, role contract.Role) error
}
