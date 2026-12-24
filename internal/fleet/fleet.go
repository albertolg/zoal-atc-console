// Package fleet flies the aircraft this console flies itself
// (docs/architecture/traffic.md, "The AI flight"): the real day's timetable,
// spawned near the real pilots, and the aircraft an operator boards. Each
// is flown by an AI pilot through an AI cockpit, which reach the console the
// way a real aircraft does.
//
// One console holds the fleet at a time and flies all of it; any other takes
// it over where it was left, from what the holder kept in Redis.
package fleet

import (
	"context"
	"fmt"
	"log/slog"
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
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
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
	// Calls says an AI pilot's call to the real pilots on its channel before
	// it is made, and Hearings is who still owes hearing it (#1135).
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
	// The pilots fly the radio: they read back, tune and make the call each
	// position expects (aipilot.Decide), through the cockpit.
	// The fleet flies them: each aircraft's motion, stepped, obeying what its
	// pilot read back.
	var drawn traffic.Store
	if cfg.Traffic {
		drawn = redisstore.NewTrafficStore(cfg.Shared)
	}
	flying := newSky(navdata.NewPlaces(data.dataset), drawn)
	cfg.Run("ai fleet", flying.run)
	// Its taxis keep their distance from the real pilots on the ground too.
	cfg.Run("ai fleet: real pilots on the ground", watchPilots(flights, flying))
	piloting := aipilot.PilotsConfig{Fly: flying.obey, Arrived: flying.arrived,
		Occupancy: redisstore.NewOccupancyStore(cfg.Shared),
		// A pilot keys up once the channel has been heard out (#1138).
		Hearings: hearings, Listeners: flights,
		// Where only the console's own aircraft are, nobody waits for a voice.
		Audible: func(ctx context.Context, flightID string, channel contract.FrequencyHz, now time.Time) bool {
			records, err := flights.List(ctx)
			if err != nil {
				return true
			}
			return flight.Audible(records, flightID, channel, flight.DefaultFreshness, now)
		}}
	// Which console flies each day's timetable flight, and which ends the
	// session of a flight whose console died: both are questions about every
	// console, so both are answered in Redis (#1079).
	flown, err := redisstore.NewClaimStore(cfg.Shared, "traffic-flown", flownFor)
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
	// Transponder codes are one pool for the whole console, the one Delivery
	// clears from (controllers.go), so a code an AI flight squawks is nobody
	// else's.
	codes := redisstore.NewBeaconStore(cfg.Shared)
	// The clearance a flight caught aloft is flying goes on the board every
	// position reads (controllers.go), and comes down when it ends.
	strips := redisstore.NewStripStore(cfg.Shared)
	pilots, cockpit, err := aipilot.NewPilots(own, cfg.Streams, aipilot.CockpitConfig{
		Consumer: cfg.Consumer, Ends: ends, Flights: flights, Kept: store.Kept, KeepOnStop: true,
		// Nothing it is told or says counts until the real pilots on its
		// channel have heard it (#1135).
		Hearings: hearings, Listeners: flights,
		Announce: func(ctx context.Context, flightID, id string, channel contract.FrequencyHz, said string) (aipilot.Announcement, error) {
			announced, err := calls.Announce(ctx, flightID, id, channel, said)
			return aipilot.Announcement{Listeners: announced.Listeners, Hearing: announced.Hearing}, err
		},
		Ended: func(ctx context.Context, flightID, reason string) {
			// A flight whose console went is nobody's fault: the next
			// console to look flies it again from the timetable.
			if givesBackFlown(reason) {
				if err := flown.Unclaim(context.WithoutCancel(ctx), flightID); err != nil {
					log.Warn("traffic flight not given back", "flight_id", flightID, "error", err)
				}
			}
			// The code it was squawking goes back to the pool, whoever gave
			// it: the spawner to a flight caught aloft, or Delivery, which
			// gives its own back too and finds nothing left here.
			releaseCode(context.WithoutCancel(ctx), codes, flightID, log)
			// And the clearance the spawner put up for it, if it was caught
			// aloft. One a controller issued is named differently and stays
			// for that controller to take down.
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
			field:      field, claims: flown, console: cfg.Consumer, roster: aboard, log: log, shift: shift}
		spawning.reset()
	}
	// One console flies the fleet at a time, and spawns for it; any other
	// takes it over where it was left.
	operator := serveAircraft(ctx, cockpit, pilots, flying, data, plans, aboard, log)
	holding := newHolder(fleetLeases, aboard, cockpit, pilots, flying, spawning, operator.serve)
	cfg.Run("ai simulator", holding.run)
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
