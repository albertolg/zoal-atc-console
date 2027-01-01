package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Holding the fleet (docs/architecture/traffic.md, "Time"): one console at a time
// flies the AI fleet, or each group of pilots' part of it (sharing.go), and any console
// can take it over where the last left it.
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
	// lost is the epoch of each lease found lost, by its name. The keeper finds
	// it and the tick hands over what it was for. keeping guards it.
	lost map[string]uint64
	// elsewhere is how many saved aircraft another console was still flying
	// when this one last looked (adopt), and busy the groups they are in where
	// the fleet is shared. Only run's goroutine reads them.
	elsewhere int
	busy      map[string]bool
	// groups is the group of each aircraft aboard, where the fleet is shared. Only
	// run's goroutine reads it. adopting is the same for the ones to be flown on.
	groups, adopting map[string]string
	// savedResting is when the resting aircraft last were (saveRestingEvery).
	savedResting time.Time
}

func newHolder(leases gateway.Ownership, aboard *roster, cockpit *aipilot.Cockpit, pilots *aipilot.Pilots,
	flying *sky, spawning *spawner, serve func(context.Context, fleetRequest),
	look func(context.Context) ([]motion.Neighbour, error)) *holder {
	return &holder{roster: aboard, leases: leases, cockpit: cockpit, pilots: pilots, fleet: flying,
		spawner: spawning, serve: serve, look: look, now: time.Now, renewEvery: redisstore.DefaultLeaseTTL / leaseLifetimes,
		lost: map[string]uint64{}, busy: map[string]bool{}, groups: map[string]string{}, adopting: map[string]string{}}
}

func (s *holder) run(ctx context.Context) error {
	ticker := time.NewTicker(simulateEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.handOver(context.WithoutCancel(ctx), aipilot.ReasonConsoleStopping)
			if s.sharing != nil {
				s.sharing.leave(context.WithoutCancel(ctx))
			}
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

// renew renews every lease held of the fleet when that is due, and reports whether
// Redis answered. A lease found lost is noted by its epoch, never against a later one
// this console has claimed since.
func (s *holder) renew(ctx context.Context, now time.Time) bool {
	s.keeping.Lock()
	defer s.keeping.Unlock()
	leases := s.all()
	if len(leases) == 0 || now.Sub(s.renewed) < s.renewEvery {
		return true
	}
	lost, err := s.leases.Renew(ctx, leases...)
	if err != nil {
		s.log.Warn("fleet lease not renewed", "error", err)
		return false
	}
	for _, lease := range lost {
		s.lost[lease.FlightID] = lease.Epoch
	}
	if len(lost) == len(leases) {
		return true
	}
	s.renewed = now
	return true
}

// lapsed is the leases held here that were found lost.
func (s *holder) lapsed() []gateway.Lease {
	s.keeping.Lock()
	defer s.keeping.Unlock()
	var out []gateway.Lease
	for _, lease := range s.all() {
		if epoch, lost := s.lost[lease.FlightID]; lost && epoch == lease.Epoch {
			out = append(out, lease)
		}
	}
	return out
}

// claimed is the moment this console took its first lease: nothing is due yet. Taken
// beside others, a lease is renewed with them, sooner than it has to be.
func (s *holder) claimed(now time.Time) {
	s.keeping.Lock()
	defer s.keeping.Unlock()
	if s.renewed.IsZero() || len(s.all()) <= 1 {
		s.renewed = now
	}
}

func (s *holder) tick(ctx context.Context) {
	now := s.now()
	if s.sharing != nil {
		if !s.shareOut(ctx, now) {
			return
		}
	} else if !s.takeWhole(ctx, now) {
		return
	}
	if !s.renew(ctx, now) {
		return
	}
	for _, lease := range s.lapsed() {
		group, shared := groupOfLease(lease.FlightID)
		if !shared {
			// It lapsed, or another console has the fleet. Either way each
			// aircraft goes as it is now, not as it was last saved: a console
			// slow enough to lose the lease was slow to save too.
			s.log.Warn("fleet lease lost")
			s.handOver(context.WithoutCancel(ctx), "fleet_lost")
			return
		}
		s.log.Warn("fleet group lease lost", "group", group)
		s.giveUp(lease.FlightID)
		s.sharing.gaveUp(group)
	}
	s.letGoLost(context.WithoutCancel(ctx), now)
	if s.sharing != nil {
		s.letGoMoved(context.WithoutCancel(ctx), now)
	}
	s.adopt(ctx, now)
	s.serveRequests(ctx)
	if now.Sub(s.saved) >= saveEvery {
		if refused := s.save(ctx, now); len(refused) > 0 && s.sharing == nil {
			s.log.Warn("ai fleet saved by a newer holder; handing it over")
			s.handOver(context.WithoutCancel(ctx), "fleet_superseded")
			return
		} else if len(refused) > 0 {
			s.log.Warn("ai aircraft saved by a newer holder; letting them go", "flight_ids", refused)
			s.letGo(context.WithoutCancel(ctx), refused, "superseded", now)
		}
		s.saved = now
	}
	if s.spawner == nil || now.Sub(s.spawned) < spawnEvery {
		return
	}
	// Nothing new is flown while the console that had the fleet, or the group,
	// still flies its own: this one cannot count those, and would fly a second
	// fleet beside them (113 aircraft at one field against an allowance of 50).
	switch {
	case s.sharing != nil:
		if err := s.spawner.spawn(ctx, s.sharing.division.pilots, s.sharing.room(s.spawner.ceiling, s.busy), now.UTC()); err != nil {
			s.log.Warn("traffic spawner tick failed", "error", err)
		}
	case s.elsewhere == 0:
		if err := s.spawner.tick(ctx); err != nil {
			s.log.Warn("traffic spawner tick failed", "error", err)
		}
	default:
		return
	}
	s.spawned = now
}

// takeWhole takes the whole fleet where no console has it, and reports whether this one
// does.
func (s *holder) takeWhole(ctx context.Context, now time.Time) bool {
	if s.Holding() {
		return true
	}
	lease, err := s.leases.Claim(ctx, fleetLeaseID)
	if err != nil {
		if !errors.Is(err, gateway.ErrFlightOwned) {
			s.log.Warn("fleet lease not claimed", "error", err)
		}
		return false
	}
	s.take(lease)
	s.claimed(now)
	s.log.Info("this console flies the ai fleet", "epoch", lease.Epoch)
	return true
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
	delete(s.groups, flightID)
}

// requestsPerTick bounds how many operator requests one tick carries out, so a
// flood of them cannot hold up renewing the lease.
const requestsPerTick = 16

// requestsRead is how many requests are looked at for the ones this console can carry
// out. Where the fleet is shared, others' stay in the line until they take them.
const requestsRead = 256

// serveRequests carries out what operators asked any console for, which only the one
// that flies the fleet can do, or the one that flies what is asked about.
func (s *holder) serveRequests(ctx context.Context) {
	if s.serve == nil {
		return
	}
	waiting, err := s.store.Requests(ctx, requestsRead)
	if err != nil {
		s.log.Warn("operator requests not read", "error", err)
		return
	}
	served := 0
	for _, body := range waiting {
		if served == requestsPerTick {
			return
		}
		var request fleetRequest
		unread := json.Unmarshal(body, &request)
		if unread == nil && s.sharing != nil && !s.carriesOut(ctx, request) {
			continue
		}
		taken, err := s.store.TakeRequest(ctx, body)
		if err != nil {
			s.log.Warn("operator request not taken", "error", err)
			return
		}
		if !taken {
			continue
		}
		served++
		if unread != nil {
			s.log.Warn("operator request unreadable", "error", unread)
			continue
		}
		s.serve(ctx, request)
	}
}

// handOver lets the whole fleet go to whichever console claims it next, each
// aircraft as it is now (letGo). No flight ends.
func (s *holder) handOver(ctx context.Context, reason string) {
	leases, flying := s.all(), s.cockpit.Aboard()
	if len(leases) == 0 && (s.sharing == nil || len(flying) == 0) {
		return
	}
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
	for _, lease := range leases {
		s.giveUp(lease.FlightID)
	}
	for _, lease := range leases {
		if err := s.leases.Release(ctx, lease); err != nil {
			s.log.Warn("fleet lease not released", "lease", lease.FlightID, "error", err)
		}
	}
	s.log.Info("ai fleet handed over", "reason", reason)
}
