package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Holding the fleet (docs/architecture/traffic.md, "Time"): one console at a time
// flies the AI fleet, and any console can take it over where the last left it.
//
// It holds the fleet lease, and while it does it spawns, saves every aircraft
// it flies in Redis, and adopts every aircraft saved there that nobody flies.
// A console that stops hands the fleet over: each aircraft is saved, let go
// without ending its flight, and the lease goes back. One that is killed
// hands over nothing, and the next holder adopts its aircraft as their leases
// lapse. Until #1079 every console flew its own fleet, and a restart ended
// the lot and flew the bubble again.
const (
	// fleetLeaseID names the fleet in the ownership leases. It is no
	// flight's, so nothing that reads a flight's lease ever reads it.
	fleetLeaseID = "simulator:fleet"
	// simulateEvery is the holder's own tick: renewing, adopting and
	// spawning are each due on it.
	simulateEvery = time.Second
	// saveEvery is how often each aircraft is saved: a console killed between
	// saves loses at most this much of its fleet's flying, which the next
	// holder computes again as it catches up.
	saveEvery = 2 * time.Second
	// keptFor is how long a saved aircraft is worth flying on. One older than
	// this has stood still in every controller's picture long enough to be a
	// different aeroplane; it is not resumed, and the sweep ends its session.
	keptFor = 5 * time.Minute
)

// holder is this console's half of holding the fleet. Its roster says whether
// it has the fleet and who is aboard; the rest is what it moves between
// consoles.
type holder struct {
	*roster
	leases  gateway.Ownership
	cockpit *aipilot.Cockpit
	pilots  *aipilot.Pilots
	fleet   *sky
	// spawner is nil where there is no timetable.
	spawner *spawner
	// serve carries out an operator's request taken from the line in Redis;
	// nil takes none.
	serve func(context.Context, fleetRequest)
	now   func() time.Time
	// renewEvery is how often the fleet lease is renewed: a third of its
	// lifetime.
	renewEvery time.Duration

	// saved is when the fleet was last saved; spawned when the spawner last
	// ran; renewed when the lease was. Only run's goroutine reads them.
	saved, spawned, renewed time.Time
}

func newHolder(leases gateway.Ownership, aboard *roster, cockpit *aipilot.Cockpit, pilots *aipilot.Pilots,
	flying *sky, spawning *spawner, serve func(context.Context, fleetRequest)) *holder {
	return &holder{roster: aboard, leases: leases, cockpit: cockpit, pilots: pilots, fleet: flying,
		spawner: spawning, serve: serve, now: time.Now, renewEvery: redisstore.DefaultLeaseTTL / 3}
}

func (s *holder) run(ctx context.Context) error {
	ticker := time.NewTicker(simulateEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.handOver(context.WithoutCancel(ctx), aipilot.ReasonConsoleStopping, true)
			return nil
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *holder) tick(ctx context.Context) {
	now := s.now()
	if !s.Holding() {
		lease, err := s.leases.Claim(ctx, fleetLeaseID)
		if err != nil {
			if !errors.Is(err, gateway.ErrFlightOwned) {
				s.log.Warn("fleet lease not claimed", "error", err)
			}
			return
		}
		s.take(lease)
		s.renewed = now
		s.log.Info("this console flies the ai fleet", "epoch", lease.Epoch)
	}
	if now.Sub(s.renewed) >= s.renewEvery {
		lease, _ := s.held()
		lost, err := s.leases.Renew(ctx, lease)
		if err != nil {
			s.log.Warn("fleet lease not renewed", "error", err)
			return
		}
		if len(lost) > 0 {
			// Another console has the fleet: what this one saved is what it
			// flies on from, and nothing saved now would be taken.
			s.log.Warn("fleet lease lost; another console flies the ai fleet")
			s.handOver(ctx, "fleet_lost", false)
			return
		}
		s.renewed = now
	}
	s.letGoLost()
	s.adopt(ctx, now)
	s.serveRequests(ctx)
	if now.Sub(s.saved) >= saveEvery {
		if !s.save(ctx, now) {
			s.log.Warn("ai fleet saved by a newer holder; handing it over")
			s.handOver(ctx, "fleet_superseded", false)
			return
		}
		s.saved = now
	}
	if s.spawner != nil && now.Sub(s.spawned) >= spawnEvery {
		if err := s.spawner.tick(ctx); err != nil {
			s.log.Warn("traffic spawner tick failed", "error", err)
		}
		s.spawned = now
	}
}

// letGoLost forgets every aircraft whose own lease the cockpit lost: another
// console flies it now.
func (s *holder) letGoLost() {
	aboard := map[string]bool{}
	for _, id := range s.cockpit.Aboard() {
		aboard[id] = true
	}
	for _, id := range s.fleet.IDs() {
		if aboard[id] {
			continue
		}
		s.forget(id)
	}
}

func (s *holder) forget(flightID string) {
	s.pilots.Forget(flightID)
	s.fleet.remove(flightID)
	if s.spawner != nil {
		s.spawner.forget(flightID)
	}
	s.drop(flightID)
}

// requestsPerTick bounds how many operator requests one tick carries out, so a
// flood of them cannot hold up renewing the lease.
const requestsPerTick = 16

// serveRequests carries out what operators asked any console for, which only
// the fleet's holder can do.
func (s *holder) serveRequests(ctx context.Context) {
	if s.serve == nil {
		return
	}
	for range requestsPerTick {
		body, found, err := s.store.NextRequest(ctx)
		if err != nil {
			s.log.Warn("operator requests not read", "error", err)
			return
		}
		if !found {
			return
		}
		var request fleetRequest
		if err := json.Unmarshal(body, &request); err != nil {
			s.log.Warn("operator request unreadable", "error", err)
			continue
		}
		s.serve(ctx, request)
	}
}

// handOver lets the whole fleet go to whichever console claims it next,
// saving each aircraft first where this console still may. No flight ends.
func (s *holder) handOver(ctx context.Context, reason string, saveFirst bool) {
	lease, held := s.held()
	if !held {
		return
	}
	if saveFirst {
		s.save(ctx, s.now())
	}
	for _, id := range s.cockpit.Aboard() {
		if err := s.cockpit.Drop(ctx, id, reason); err != nil {
			s.log.Warn("ai aircraft not handed over", "flight_id", id, "error", err)
		}
		s.forget(id)
	}
	for _, id := range s.fleet.IDs() {
		s.forget(id)
	}
	if s.spawner != nil {
		s.spawner.reset()
	}
	s.giveUp()
	if err := s.leases.Release(ctx, lease); err != nil {
		s.log.Warn("fleet lease not released", "error", err)
	}
	s.log.Info("ai fleet handed over", "reason", reason)
}
