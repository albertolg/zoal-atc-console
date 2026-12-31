package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Holding the fleet (docs/architecture/traffic.md, "Time"): one console at a time
// flies the AI fleet, and any console can take it over where the last left it.
//
// The holder has the fleet lease, and while it does it spawns, saves every
// aircraft it flies in Redis, and adopts every aircraft saved there that
// nobody flies. A console that stops hands the fleet over: each aircraft is
// saved and let go without ending its flight, and the lease is released. One
// that is killed hands over nothing, and the next holder adopts its aircraft
// as their leases lapse.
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
	// leaseLifetimes is how many renewals make a lease's lifetime (newHolder).
	leaseLifetimes = 3
	// keptFor is how long a saved aircraft is worth flying on. An older one
	// has stood still in every controller's picture too long to resume; the
	// sweep ends its session.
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
	// look is where the real pilots on the ground are, read before aircraft
	// are flown on among them; nil where there are none to see.
	look func(context.Context) ([]motion.Neighbour, error)
	now  func() time.Time
	// renewEvery is how often the fleet lease is renewed: a third of its
	// lifetime.
	renewEvery time.Duration

	// saved is when the fleet was last saved; spawned when the spawner last
	// ran. Only run's goroutine reads them.
	saved, spawned time.Time
	// keeping guards renewed, which is when the lease was last renewed: the
	// tick and the keeper both renew.
	keeping sync.Mutex
	renewed time.Time
	// lostEpoch is the epoch of a fleet lease found lost, zero for none. The
	// keeper finds it and the tick hands the fleet over.
	lostEpoch atomic.Uint64
	// elsewhere is how many saved aircraft another console was still flying
	// when this one last looked (adopt). Only run's goroutine reads it.
	elsewhere int
	// savedResting is when the resting aircraft last were (saveRestingEvery).
	savedResting time.Time
}

func newHolder(leases gateway.Ownership, aboard *roster, cockpit *aipilot.Cockpit, pilots *aipilot.Pilots,
	flying *sky, spawning *spawner, serve func(context.Context, fleetRequest),
	look func(context.Context) ([]motion.Neighbour, error)) *holder {
	return &holder{roster: aboard, leases: leases, cockpit: cockpit, pilots: pilots, fleet: flying,
		spawner: spawning, serve: serve, look: look, now: time.Now, renewEvery: redisstore.DefaultLeaseTTL / leaseLifetimes}
}

func (s *holder) run(ctx context.Context) error {
	ticker := time.NewTicker(simulateEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.handOver(context.WithoutCancel(ctx), aipilot.ReasonConsoleStopping)
			return nil
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

// keepLease renews the fleet lease apart from the tick, so a tick that takes longer
// than the lease lasts does not lose the fleet. Spawning for ten fields at once
// took one tick past 15 s (the 500-aircraft run of 30 December 2026): another
// console claimed the lapsed lease 22 s after the first, and from then on two
// flew a fleet each. It only renews and notes a loss. Handing over is the
// tick's, which owns everything else the holder has.
func (s *holder) keepLease(ctx context.Context) error {
	ticker := time.NewTicker(s.renewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.renew(ctx, s.now())
		}
	}
}

// renew renews the fleet lease when that is due, and reports whether Redis
// answered. A lease found lost is noted by its epoch (lostEpoch), never
// against a later one this console has claimed since.
func (s *holder) renew(ctx context.Context, now time.Time) bool {
	s.keeping.Lock()
	defer s.keeping.Unlock()
	lease, held := s.held()
	if !held || now.Sub(s.renewed) < s.renewEvery {
		return true
	}
	lost, err := s.leases.Renew(ctx, lease)
	if err != nil {
		s.log.Warn("fleet lease not renewed", "error", err)
		return false
	}
	if len(lost) > 0 {
		s.lostEpoch.Store(lease.Epoch)
		return true
	}
	s.renewed = now
	return true
}

// claimed is the moment this console took the fleet: nothing is due yet.
func (s *holder) claimed(now time.Time) {
	s.keeping.Lock()
	defer s.keeping.Unlock()
	s.renewed = now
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
		s.claimed(now)
		s.log.Info("this console flies the ai fleet", "epoch", lease.Epoch)
	}
	if !s.renew(ctx, now) {
		return
	}
	if lease, _ := s.held(); lease.Epoch != 0 && s.lostEpoch.Load() == lease.Epoch {
		// It lapsed, or another console has the fleet. Either way each
		// aircraft goes as it is now, not as it was last saved: a console
		// slow enough to lose the lease was slow to save too.
		s.log.Warn("fleet lease lost")
		s.handOver(context.WithoutCancel(ctx), "fleet_lost")
		return
	}
	s.letGoLost(context.WithoutCancel(ctx), now)
	s.adopt(ctx, now)
	s.serveRequests(ctx)
	if now.Sub(s.saved) >= saveEvery {
		if !s.save(ctx, now) {
			s.log.Warn("ai fleet saved by a newer holder; handing it over")
			s.handOver(context.WithoutCancel(ctx), "fleet_superseded")
			return
		}
		s.saved = now
	}
	// Nothing new is flown while the console that had the fleet still flies
	// its own: this one cannot count those, and would fly a second fleet
	// beside them (113 aircraft at one field against an allowance of 50).
	if s.spawner != nil && s.elsewhere == 0 && now.Sub(s.spawned) >= spawnEvery {
		if err := s.spawner.tick(ctx); err != nil {
			s.log.Warn("traffic spawner tick failed", "error", err)
		}
		s.spawned = now
	}
}

// letGoLost lets go every aircraft whose own lease the cockpit lost. Where
// another console took it, that console flies it now. Where the lease only
// lapsed, it is saved as it is, and adopted again like any other nobody flies.
func (s *holder) letGoLost(ctx context.Context, now time.Time) {
	aboard := map[string]bool{}
	for _, id := range s.cockpit.Aboard() {
		aboard[id] = true
	}
	var lost []string
	for _, id := range s.fleet.IDs() {
		if !aboard[id] {
			lost = append(lost, id)
		}
	}
	if len(lost) > 0 {
		s.letGo(ctx, lost, "lease_lost", now)
	}
}

// letGo saves each aircraft as this console leaves it and gives up its lease,
// so whichever console flies it on has everything its pilot was told. The order
// matters: the pilots stop first, or something heard, tuned or flown after the
// save is lost with the controller believing it done; and the lease goes last,
// so nobody adopts an aircraft before its save is written.
//
// One that another console may have flown meanwhile is not saved: its state
// here is the older one.
func (s *holder) letGo(ctx context.Context, flightIDs []string, reason string, now time.Time) {
	release := s.pilots.Hold()
	defer release()
	newest := s.cockpit.Still(ctx, flightIDs)
	who := s.aircraft()
	for _, id := range flightIDs {
		if aircraft, known := who[id]; known && newest[id] {
			s.saveOne(ctx, aircraft, now)
		}
	}
	for _, id := range flightIDs {
		if err := s.cockpit.Drop(ctx, id, reason); err != nil {
			s.log.Warn("ai aircraft not handed over", "flight_id", id, "error", err)
		}
		s.forget(id)
	}
}

// forget is an aircraft this console no longer has aboard. It is still in the
// sky for the ones around it: the next adopt finds where it is, or that it left.
func (s *holder) forget(flightID string) {
	s.pilots.Forget(flightID)
	s.fleet.unclaim(flightID)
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

// handOver lets the whole fleet go to whichever console claims it next, each
// aircraft as it is now (letGo). No flight ends.
func (s *holder) handOver(ctx context.Context, reason string) {
	lease, held := s.held()
	if !held {
		return
	}
	flying := s.cockpit.Aboard()
	for _, id := range s.fleet.IDs() {
		if !slices.Contains(flying, id) {
			flying = append(flying, id)
		}
	}
	s.letGo(ctx, flying, reason, s.now())
	s.fleet.expect(nil, nil)
	if s.spawner != nil {
		s.spawner.reset()
	}
	s.giveUp()
	if err := s.leases.Release(ctx, lease); err != nil {
		s.log.Warn("fleet lease not released", "error", err)
	}
	s.log.Info("ai fleet handed over", "reason", reason)
}
