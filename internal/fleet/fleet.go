// Package fleet flies the aircraft this console flies itself
// (docs/architecture/traffic.md, "The AI flight"): the real day's timetable,
// spawned near the real pilots, and the aircraft an operator boards. Each
// is flown by an AI pilot through an AI cockpit, which reach the console the
// way a real aircraft does.
//
// One console holds the fleet at a time and flies all of it, or, where the consoles
// share it (Config.ByGroup), each holds some of the groups of pilots and flies what is
// around those. Any other takes over where one left off, from what it kept in Redis.
package fleet

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// aiModeSBase is the first address of the block AI flights are given: inside
// ICAO's allocated range (above 004000, Annex 10 Vol III Table 9-1), and apart
// from the mock fleet's.
const aiModeSBase uint32 = 0xC10000

// published is the simulator's data as the fleet reads it: the active
// dataset, and the position directory over it.
type published struct {
	dataset   *navdata.Dataset
	directory *routing.Directory
}

// Config is what the console hands the fleet.
type Config struct {
	Shared    *redisstore.Client
	Streams   *redisstore.Streams
	Dataset   *navdata.Dataset
	Directory *routing.Directory
	// Ownership is the gateway's flight lease, which an AI cockpit holds the
	// way a real aircraft's socket does.
	Ownership gateway.Ownership
	Flights   *flight.Flights
	// Calls announces an AI pilot's call to the real pilots on its channel
	// before it is made, and Hearings is who has still to hear it.
	Calls    *transmission.Calls
	Hearings frequency.Hearings
	// Field is the runway in use, which a departure is spawned onto.
	Field contract.Configuration

	// Timetable is the real day's traffic, flown near the real pilots. Nil
	// spawns nothing; an operator can still board aircraft.
	Timetable *timetable.Timetable
	// TimetableAt, HH:MM UTC, flies the timetable from that time of day
	// whenever the console starts. Empty flies the wall clock's hour.
	TimetableAt string
	// Traffic draws each aircraft for traffic_v1 clients.
	Traffic bool
	// Ceiling is the most flights this console flies at once. Zero is
	// DefaultCeiling.
	Ceiling int
	// ByGroup shares the fleet out between the consoles that have it set, by group of
	// pilots (sharing.go). Without it, or without a timetable, one console flies the
	// whole of it, and any that share it stand back while it does.
	ByGroup bool

	// Consumer names this console in every consumer group and lease.
	Consumer string
	// Run starts one long-lived component and keeps it running; it must not
	// block. The name is for the operator.
	Run func(name string, component func(context.Context) error)
}

// Fleet is the fleet a console started.
type Fleet struct {
	// Operator is the operator's door to it (internal/web controller.Traffic).
	Operator *Operator
}

// Start starts the fleet: its motion, its pilots and cockpit, the spawner
// when there is a timetable, and the holder that decides which console
// flies it. An operator boards an aircraft at POST /v1/traffic/ai/aircraft.
func Start(ctx context.Context, cfg Config, log *slog.Logger) (*Fleet, error) {
	if cfg.Shared == nil || cfg.Streams == nil || cfg.Dataset == nil || cfg.Directory == nil ||
		cfg.Ownership == nil || cfg.Flights == nil || cfg.Calls == nil {
		return nil, fmt.Errorf("fleet: shared state, streams, the dataset, a directory, the lease, flights and calls are required")
	}
	if cfg.Run == nil {
		return nil, fmt.Errorf("fleet: a way to run components is required")
	}
	if log == nil {
		log = slog.Default()
	}
	data := published{dataset: cfg.Dataset, directory: cfg.Directory}
	own, flights, day, calls, hearings, field := cfg.Ownership, cfg.Flights, cfg.Timetable, cfg.Calls, cfg.Hearings, cfg.Field
	// The pilots work the radio through the cockpit: they read back, tune and
	// make the call each position expects (aipilot.Decide). The fleet moves
	// each aircraft, obeying what its pilot read back.
	var drawn picture
	if cfg.Traffic {
		drawn = redisstore.NewTrafficStore(cfg.Shared)
	}
	flying := newSky(navdata.NewPlaces(data.dataset), drawn)
	cfg.Run("ai fleet", flying.run)
	// Its taxis keep their distance from the real pilots on the ground too.
	cfg.Run("ai fleet: real pilots on the ground", watchPilots(flights, flying))
	piloting := aipilot.PilotsConfig{Fly: flying.obey, Arrived: flying.arrived, StoppedForTraffic: flying.stoppedForTraffic, UnableApproach: flying.unableApproach,
		Standing:  flying.standing,
		Occupancy: redisstore.NewOccupancyStore(cfg.Shared),
		// A pilot keys up only once everything said on the channel has been
		// heard.
		Hearings: hearings, Listeners: flights,
		// Where only the console's own aircraft are, nobody waits for a voice.
		Audible: func(ctx context.Context, now time.Time) func(string, contract.FrequencyHz) bool {
			pilots, err := flights.Pilots(ctx)
			return func(flightID string, channel contract.FrequencyHz) bool {
				if err != nil {
					return true
				}
				// Its own record is read only where a pilot is on its channel
				// at all: how far apart they are then decides it.
				if !slices.ContainsFunc(pilots, func(r flight.Record) bool {
					return r.Addressable(channel, flight.DefaultFreshness, now)
				}) {
					return false
				}
				records := pilots
				if speaker, found, _ := flights.Get(ctx, flightID); found {
					records = append(slices.Clip(pilots), speaker)
				}
				return flight.Audible(records, flightID, channel, flight.DefaultFreshness, now)
			}
		}}
	// Which console flies each day's timetable flight, and which ends the
	// session of a flight whose console died, are decided across every
	// console, so both claims are kept in Redis.
	flown, err := redisstore.NewClaimStore(cfg.Shared, "traffic-flown", flownFor)
	if err != nil {
		return nil, err
	}
	away, err := redisstore.NewClaimStore(cfg.Shared, "traffic-flown", awayFor)
	if err != nil {
		return nil, err
	}
	ends, err := redisstore.NewClaimStore(cfg.Shared, "ai-session-ended", time.Hour)
	if err != nil {
		return nil, err
	}
	// Every aircraft the fleet flies is kept in Redis, so the console that
	// holds the fleet next flies it on from where it was.
	store, err := redisstore.NewAIAircraftStore(cfg.Shared, keptFor)
	if err != nil {
		return nil, err
	}
	fleetLeases, err := redisstore.NewOwnershipStore(cfg.Shared, cfg.Consumer, 0)
	if err != nil {
		return nil, err
	}
	// Transponder codes come from the one pool Delivery clears from, so a code
	// an AI flight squawks is nobody else's.
	codes := redisstore.NewBeaconStore(cfg.Shared)
	// The clearance of a flight caught aloft goes on the board every position
	// reads, and comes down when the flight ends.
	strips := redisstore.NewStripStore(cfg.Shared)
	pilots, cockpit, err := aipilot.NewPilots(own, cfg.Streams, aipilot.CockpitConfig{
		Consumer: cfg.Consumer, Ends: ends, Flights: flights, Kept: store.Kept, KeepOnStop: true,
		// Nothing it is told or says counts until the real pilots on its
		// channel have heard it.
		Hearings: hearings, Listeners: flights,
		Announce: func(ctx context.Context, flightID, id string, channel contract.FrequencyHz, said string) (aipilot.Announcement, error) {
			announced, err := calls.Announce(ctx, flightID, id, channel, said)
			return aipilot.Announcement{Listeners: announced.Listeners, Hearing: announced.Hearing}, err
		},
		Ended: func(ctx context.Context, flightID, reason string) {
			// A flight whose console stopped or died can be flown again from
			// the timetable by the next console to look.
			if givesBackFlown(reason) {
				if err := flown.Unclaim(context.WithoutCancel(ctx), flightID); err != nil {
					log.Warn("traffic flight not given back", "flight_id", flightID, "error", err)
				}
			}
			// The code goes back to the pool, whoever assigned it. Delivery
			// also releases its own, and then there is nothing left to release
			// here.
			releaseCode(context.WithoutCancel(ctx), codes, flightID, log)
			// Only the clearance the spawner put up for a flight caught aloft
			// is withdrawn. One a controller issued has another ID and is that
			// controller's to take down.
			if err := strips.Withdraw(context.WithoutCancel(ctx), flightID, caughtAloftClearance(flightID)); err != nil {
				log.Warn("ai flight's clearance not taken down", "flight_id", flightID, "error", err)
			}
		},
	}, piloting, log)
	if err != nil {
		return nil, err
	}
	cfg.Run("ai cockpit", cockpit.Run)
	cfg.Run("ai pilots", pilots.Run)
	plans := redisstore.NewFlightPlanStore(cfg.Shared, 0)
	aboard := newRoster(store, log)
	if cfg.ByGroup && day != nil {
		aboard.sharing = newSharing(cfg.Consumer, cfg.Ceiling, redisstore.NewFleetConsoleStore(cfg.Shared), fleetLeases, log)
	}
	var spawning *spawner
	if day != nil {
		shift, err := timetableShift(cfg.TimetableAt, time.Now())
		if err != nil {
			return nil, err
		}
		if shift != 0 {
			log.Info("timetable flown from a chosen hour", "timetable_at", cfg.TimetableAt, "shift", shift.Round(time.Second))
		}
		spawning = &spawner{day: day, data: data, flights: flights, cockpit: cockpit, pilots: pilots,
			fleet: flying, plans: plans, sizes: aircraft.FAACharacteristics(), codes: codes, strips: strips,
			standHolds: redisstore.NewStandStore(cfg.Shared),
			field:      field, claims: flown, away: away, console: cfg.Consumer, roster: aboard, log: log, shift: shift,
			ceiling: cfg.Ceiling}
		if aboard.sharing != nil {
			spawning.issued = addressesFrom(cfg.Consumer)
		}
		spawning.reset()
	}
	// A console flies the fleet, or its groups of it, and spawns for it; any other
	// takes it over where it was left.
	operator := serveAircraft(ctx, cockpit, pilots, flying, data, plans, aboard, log)
	holding := newHolder(fleetLeases, aboard, cockpit, pilots, flying, spawning, operator.serve, lookForPilots(flights))
	cfg.Run("ai simulator", holding.run)
	cfg.Run("ai fleet lease", holding.keepLease)
	return &Fleet{Operator: operator}, nil
}

func firstOf(stations []contract.StationView, roles ...contract.Role) contract.FrequencyHz {
	for _, role := range roles {
		for _, station := range stations {
			if station.Role == role && station.FrequencyHz != 0 {
				return station.FrequencyHz
			}
		}
	}
	return 0
}
