package fleet

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// shareOut settles which groups this console holds: it says what it has, works the
// groups out, takes those that are its to take, and gives up those that are no more or
// that even the consoles out. It reports whether this console may go on flying.
//
// A console that does not share the fleet may hold the whole of it, before every
// console shares it or after one was told not to. It flies all of it, and this one lets
// go of what it has.
func (s *holder) shareOut(ctx context.Context, now time.Time) bool {
	shared := s.sharing
	s.regroup(ctx)
	if err := shared.exchange(ctx, s.says(now)); err != nil {
		s.log.Warn("fleet consoles not read", "error", err)
		return false
	}
	whole, err := shared.read(ctx, s.holds)
	if err != nil {
		s.log.Warn("fleet groups not read", "error", err)
		return false
	}
	if whole {
		s.handOver(context.WithoutCancel(ctx), "fleet_flown_whole")
		return false
	}
	if shared.division == nil || now.Sub(shared.divided) >= spawnEvery {
		s.spawner.expectDescents(shared.descending())
		if pilots, err := s.spawner.pilotsNow(ctx, now); err == nil {
			shared.divide(pilots, now)
			s.regroup(ctx)
		} else {
			s.log.Warn("fleet groups not worked out: pilots not read", "error", err)
			if shared.division == nil {
				return false
			}
		}
	}
	groups := shared.division.groups()
	for _, lease := range s.all() {
		if group, _ := groupOfLease(lease.FlightID); !slices.Contains(groups, group) {
			s.release(ctx, lease, "the group is no more")
		}
	}
	for _, group := range shared.toTake() {
		lease, err := s.leases.Claim(ctx, leaseOf(group))
		if err != nil {
			if !errors.Is(err, gateway.ErrFlightOwned) {
				s.log.Warn("fleet group not claimed", "group", group, "error", err)
			}
			continue
		}
		s.take(lease)
		s.claimed(now)
		shared.took(group)
		s.log.Info("this console flies a group of the ai fleet", "group", group,
			"pilots", len(shared.division.members(group)), "epoch", lease.Epoch)
	}
	flying := map[string]int{}
	for _, group := range s.groups {
		flying[group]++
	}
	if group, give := shared.toGive(flying, now); give {
		for _, lease := range s.all() {
			if lease.FlightID == leaseOf(group) {
				s.release(ctx, lease, "another console is less full")
			}
		}
	}
	return true
}

// release gives a group up. Its aircraft are flown on here until another console has
// it (letGoMoved).
func (s *holder) release(ctx context.Context, lease gateway.Lease, why string) {
	group, _ := groupOfLease(lease.FlightID)
	s.giveUp(lease.FlightID)
	s.sharing.gaveUp(group)
	if err := s.leases.Release(ctx, lease); err != nil {
		s.log.Warn("fleet group lease not released", "group", group, "error", err)
	}
	s.log.Info("fleet group given up", "group", group, "why", why)
}

// regroup works out which group each aircraft aboard is in now.
func (s *holder) regroup(ctx context.Context) {
	if s.sharing.division == nil {
		return
	}
	for _, id := range s.fleet.IDs() {
		if w, found := s.fleet.whereabouts(id, s.fieldAt(ctx)); found {
			w.Group = s.groups[id]
			s.groups[id] = s.sharing.division.belongs(&w)
		}
	}
}

// fieldAt is where a field is, nil for one nobody knows.
func (s *holder) fieldAt(ctx context.Context) func(string) *motion.Point {
	return func(icao string) *motion.Point {
		if s.spawner == nil || icao == "" {
			return nil
		}
		return s.spawner.airportPoint(ctx, icao)
	}
}

// says is what this console says of itself to the others.
func (s *holder) says(now time.Time) consoleSays {
	out := consoleSays{At: now, Seats: s.sharing.seats, Flying: len(s.groups), Groups: map[string]groupHeld{}}
	if s.sharing.division == nil {
		return out
	}
	for _, lease := range s.all() {
		group, _ := groupOfLease(lease.FlightID)
		held := groupHeld{Pilots: s.sharing.division.members(group), Descending: map[string]string{}}
		for _, pilot := range held.Pilots {
			if field, coming := s.spawner.descending[pilot]; coming {
				held.Descending[pilot] = field
			}
		}
		out.Groups[group] = held
	}
	for id, group := range s.groups {
		held, ours := out.Groups[group]
		w, found := s.fleet.whereabouts(id, s.fieldAt(context.Background()))
		if !ours || !found || w.Field == "" || slices.Contains(held.Fields, w.Field) {
			continue
		}
		held.Fields = append(held.Fields, w.Field)
		out.Groups[group] = held
	}
	return out
}

// letGoMoved lets go every aircraft whose group another console holds: groups joined or
// parted, an aircraft flew from one to another, or this console gave the group up. One
// whose group nobody holds yet is flown on here.
func (s *holder) letGoMoved(ctx context.Context, now time.Time) {
	var moved []string
	for _, id := range s.fleet.IDs() {
		if s.sharing.another(s.groups[id]) {
			moved = append(moved, id)
		}
	}
	if len(moved) == 0 {
		return
	}
	slices.Sort(moved)
	flown := map[string]int64{}
	for _, id := range moved {
		if timetabled, spawned := s.spawner.spawned[id]; spawned {
			flown[id] = timetabled
		}
	}
	s.log.Info("ai aircraft go to the console that flies their group", "aircraft", len(moved))
	s.letGo(ctx, moved, "group_moved", now)
	for _, timetabled := range flown {
		// Flown here no more, and by whom is the claims' to say.
		delete(s.spawner.flown, timetabled)
	}
}

// carriesOut is whether an operator's request is this console's: it flies the aircraft
// that is to leave, or the place the new one is to be.
func (s *holder) carriesOut(ctx context.Context, request fleetRequest) bool {
	if request.Kind == requestLeave || request.Board == nil {
		return slices.Contains(s.cockpit.Aboard(), request.FlightID)
	}
	return s.sharing.flies(placeOf(request.Board, s.fieldAt(ctx)))
}

// placeOf is where an operator asks an aircraft to be put.
func placeOf(request *BoardRequest, fieldAt func(string) *motion.Point) *whereabouts {
	if air := request.Airborne; air != nil {
		return &whereabouts{At: motion.At(air.LatitudeDeg, air.LongitudeDeg)}
	}
	w := &whereabouts{Field: request.Airport}
	if at := fieldAt(request.Airport); at != nil {
		w.At = *at
	}
	return w
}
