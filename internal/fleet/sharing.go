package fleet

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Sharing the fleet between consoles (docs/architecture/traffic.md, "Sharing the
// fleet"). Each group of pilots has a lease, and the console holding it flies every
// aircraft around that group. A group nobody holds goes to the console that is least
// full, and a console gives one up where that clearly evens the two out.
const (
	// groupLeasePrefix begins the name of a group's lease. What follows is the
	// group's.
	groupLeasePrefix = fleetLeaseID + ":"
	// consoleCounts is how old what a console says of itself may be before it is
	// taken to have gone: a lease's lifetime, when its groups are free too.
	consoleCounts = redisstore.DefaultLeaseTTL
	// consoleAnswers is how old it may be for a console to be given another group: a few
	// of its ticks. One just killed counts until its leases run out, and looks the
	// emptiest as they do. In the load run of 1 January 2027 both consoles left gave a
	// group up to it, and took it back two seconds later.
	consoleAnswers = 5 * time.Second
	// consoleForgotten is when a console is taken off the list: long after the slowest
	// of them would have said something.
	consoleForgotten = 20 * consoleCounts
	// evenEvery is the least time between two groups one console gives up to another:
	// its aircraft change consoles, which each of them notices once.
	evenEvery = 30 * time.Second
	// settled is how long a console answers before another gives it a group. One that is
	// starting reads the dataset on every core: in the simulated flight of 1 January 2027
	// a field's 19 aircraft, given to one four seconds old, were not heard for 10 s at the
	// median, and for 2 s by one that had settled. A group nobody holds it takes at once.
	settled = 30 * time.Second
	// groupWeighs is how many aircraft a group counts as beside those it has: one just
	// begun has none yet and will have, and consoles that start together take one each.
	groupWeighs = 10
)

// groupHeld is what the console holding a group says of it, for every console to work
// out the same groups from.
type groupHeld struct {
	Pilots []string `json:"pilots"`
	// Descending is the field each of them past the top of their descent is going to.
	Descending map[string]string `json:"descending,omitempty"`
	// Fields is where the group has aircraft on the ground.
	Fields []string `json:"fields,omitempty"`
}

// consoleSays is what a console says of itself to the others.
type consoleSays struct {
	At time.Time `json:"at"`
	// Seats is how many groups it can fly at their full allowance, and Flying how
	// many aircraft it has.
	Seats  int                  `json:"seats"`
	Flying int                  `json:"flying"`
	Groups map[string]groupHeld `json:"groups,omitempty"`
}

// heldBy is which console holds each flight or group named (redis.OwnershipStore).
type heldBy interface {
	Holders(ctx context.Context, ids []string) (map[string]flight.Holding, error)
}

// sharing is what one console knows of how the fleet is shared out.
type sharing struct {
	console string
	seats   int
	said    *redisstore.FleetConsoleStore
	leases  heldBy
	log     *slog.Logger

	// consoles is what every console last said, this one too, and heard is when that
	// was read. One that has said nothing for consoleCounts takes no more groups, and
	// keeps the ones it has the leases of.
	consoles map[string]consoleSays
	heard    time.Time
	// answering is since when each console has answered without a break.
	answering map[string]time.Time
	// divided is when the groups were last worked out, and evened when this console
	// last gave one up.
	divided, evened time.Time

	// mu guards what an operator's request reads as well (flies).
	mu sync.Mutex
	// division is the groups as last worked out, nil before the first time.
	division *division
	// holders is the console holding each group, as last read.
	holders map[string]string
}

func newSharing(console string, ceiling int, said *redisstore.FleetConsoleStore, leases heldBy, log *slog.Logger) *sharing {
	if ceiling <= 0 {
		ceiling = DefaultCeiling
	}
	return &sharing{console: console, seats: max(ceiling/fleetCap, 1), said: said, leases: leases, log: log,
		consoles: map[string]consoleSays{}, answering: map[string]time.Time{}, holders: map[string]string{}}
}

func leaseOf(group string) string { return groupLeasePrefix + group }

// groupOfLease is the group a lease is for, false for the whole fleet's.
func groupOfLease(lease string) (string, bool) { return strings.CutPrefix(lease, groupLeasePrefix) }

// exchange says what this console holds and reads what every other does.
func (s *sharing) exchange(ctx context.Context, mine consoleSays) error {
	body, err := json.Marshal(mine)
	if err != nil {
		return err
	}
	all, err := s.said.Exchange(ctx, s.console, body)
	if err != nil {
		return err
	}
	s.consoles = map[string]consoleSays{s.console: mine}
	var gone []string
	for console, body := range all {
		if console == s.console {
			continue
		}
		var says consoleSays
		unread := json.Unmarshal(body, &says) != nil
		if unread || mine.At.Sub(says.At) >= consoleForgotten {
			gone = append(gone, console)
			continue
		}
		s.consoles[console] = says
	}
	s.heard = mine.At
	s.note()
	if err := s.said.Remove(ctx, gone...); err != nil {
		s.log.Debug("consoles that have gone not forgotten", "error", err)
	}
	return nil
}

// note keeps since when each console has answered.
func (s *sharing) note() {
	since := map[string]time.Time{}
	for console, says := range s.consoles {
		if s.heard.Sub(says.At) >= consoleAnswers {
			continue
		}
		since[console] = s.heard
		if before, found := s.answering[console]; found {
			since[console] = before
		}
	}
	s.answering = since
}

// counts is whether a console has said something lately.
func (s *sharing) counts(says *consoleSays) bool { return s.heard.Sub(says.At) < consoleCounts }

// descending is the field the other consoles say each pilot is coming down to.
func (s *sharing) descending() map[string]string {
	out := map[string]string{}
	for console, says := range s.consoles {
		if console == s.console {
			continue
		}
		for _, held := range says.Groups {
			maps.Copy(out, held.Descending)
		}
	}
	return out
}

// divide works the groups out again from the pilots there are now.
//
// A console held up for longer than consoleCounts still has the leases of its groups,
// which are renewed apart from everything else it does. Its groups keep their names:
// under another, somebody else would take the same pilots and fly a second fleet beside
// the first.
func (s *sharing) divide(pilots []realPilot, now time.Time) {
	was, fields := map[string]string{}, map[string]string{}
	for _, console := range slices.Sorted(maps.Keys(s.consoles)) {
		says := s.consoles[console]
		groups := says.Groups
		for _, name := range slices.Sorted(maps.Keys(groups)) {
			if !s.counts(&says) && s.holders[name] != console {
				continue
			}
			for _, pilot := range groups[name].Pilots {
				was[pilot] = name
			}
			for _, field := range groups[name].Fields {
				if have, found := fields[field]; !found || name < have {
					fields[field] = name
				}
			}
		}
	}
	d := divide(pilots, was, fields)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.division, s.divided = d, now
}

// read asks who holds each group there is, or that a console says it has, and reports
// whether one console holds the whole fleet: one that does not share it, which flies
// all of it until it lets go.
//
// A group this console is said to hold and has no lease of (ours) is one it gave up, or
// had before it was started again. It is nobody's here until that lease runs out.
func (s *sharing) read(ctx context.Context, ours func(leaseID string) bool) (whole bool, err error) {
	groups := map[string]bool{}
	if s.division != nil {
		for _, group := range s.division.groups() {
			groups[group] = true
		}
	}
	for _, says := range s.consoles {
		for group := range says.Groups {
			groups[group] = true
		}
	}
	ids := []string{fleetLeaseID}
	for group := range groups {
		ids = append(ids, leaseOf(group))
	}
	holdings, err := s.leases.Holders(ctx, ids)
	if err != nil {
		return false, err
	}
	holders := map[string]string{}
	for id, holding := range holdings {
		if group, found := groupOfLease(id); found {
			holders[group] = holding.Console
			if holding.Console == s.console && !ours(id) {
				holders[group] = s.console + " (before)"
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holders = holders
	_, whole = holdings[fleetLeaseID]
	return whole, nil
}

// took and gaveUp keep the holders true between two reads.
func (s *sharing) took(group string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holders[group] = s.console
}

func (s *sharing) gaveUp(group string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holders[group] == s.console {
		delete(s.holders, group)
	}
}

// another is whether some other console holds it.
func (s *sharing) another(group string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	holder, held := s.holders[group]
	return held && holder != s.console
}

// flies is whether this console flies what is at a place.
func (s *sharing) flies(w *whereabouts) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.division != nil && s.holders[s.division.belongs(w)] == s.console
}

// load is how full each console is: the groups it holds now, and the aircraft.
type load struct {
	console       string
	seats, groups int
	flying        int
}

// with is how full it would be with so much more weight (groupWeighs), for its ceiling.
//
// It goes by aircraft. By the number of groups, a pilot passing through counted as much
// as a whole field: in the simulated flight of 1 January 2027 a console that was started
// again was given three such groups with 5 aircraft, and the other kept both fields:
// 116.
func (l *load) with(more float64) float64 {
	return (float64(l.groups*groupWeighs+l.flying) + more) / float64(max(l.seats, 1))
}

// loads is how full each console is that has said something within so long.
func (s *sharing) loads(within time.Duration) []*load {
	var out []*load
	for console, says := range s.consoles {
		if s.heard.Sub(says.At) >= within {
			continue
		}
		l := &load{console: console, seats: says.Seats, flying: says.Flying}
		for _, holder := range s.holders {
			if holder == console {
				l.groups++
			}
		}
		out = append(out, l)
	}
	return out
}

// emptiest is the console a group goes to: the least full with a new one, then by name,
// so that every console answers the same.
func emptiest(loads []*load) *load {
	return slices.MinFunc(loads, func(a, b *load) int {
		return cmp.Or(cmp.Compare(a.with(groupWeighs), b.with(groupWeighs)), strings.Compare(a.console, b.console))
	})
}

// toTake is the groups nobody holds that are this console's to take.
func (s *sharing) toTake() []string {
	loads := s.loads(consoleCounts)
	var out []string
	for _, group := range s.division.groups() {
		if _, held := s.holders[group]; held {
			continue
		}
		next := emptiest(loads)
		next.groups++
		if next.console == s.console {
			out = append(out, group)
		}
	}
	return out
}

// toGive is the group this console gives up so the consoles are evenly full: of those
// worth moving, the one that leaves the fuller of the two least full. It goes to a
// console that has settled. flying is how many aircraft this one has in each group.
//
// One is worth moving where the console it goes to would be less full than this one is
// now, by half the group or more. Its aircraft are not heard for two or three seconds as
// they change consoles, and a group that only just evened them out would soon come back.
func (s *sharing) toGive(flying map[string]int, now time.Time) (string, bool) {
	var own *load
	var loads []*load
	for _, l := range s.loads(consoleAnswers) {
		if l.console == s.console {
			own = l
		}
		if since, answers := s.answering[l.console]; l.console == s.console || answers && s.heard.Sub(since) >= settled {
			loads = append(loads, l)
		}
	}
	if own == nil || own.groups < 2 || now.Sub(s.evened) < evenEvery {
		return "", false
	}
	other := emptiest(loads)
	weight := func(group string) float64 { return float64(groupWeighs + flying[group]) }
	var worth []string
	for group, holder := range s.holders {
		if holder == s.console && other.with(1.5*weight(group)) <= own.with(0) {
			worth = append(worth, group)
		}
	}
	if len(worth) == 0 {
		return "", false
	}
	fuller := func(group string) float64 {
		return max(own.with(-weight(group)), other.with(weight(group)))
	}
	s.evened = now
	return slices.MinFunc(worth, func(a, b string) int {
		return cmp.Or(cmp.Compare(fuller(a), fuller(b)), cmp.Compare(flying[a], flying[b]), strings.Compare(a, b))
	}), true
}

// room is what this console may fly around each group: nothing in one it does not
// hold, or in one another console still flies aircraft of.
func (s *sharing) room(ceiling int, busy map[string]bool) *allowance {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, held := s.division, 0
	for _, group := range d.names {
		if s.holders[group] == s.console {
			held++
		}
	}
	return newAllowance(d.pilots, d.roots, held, ceiling, func(root int) bool {
		group := d.names[root]
		return s.holders[group] == s.console && !busy[group]
	})
}

// leave takes this console off the list, so that its groups go to others at once.
func (s *sharing) leave(ctx context.Context) {
	if err := s.said.Remove(ctx, s.console); err != nil {
		s.log.Debug("this console not taken off the fleet's list", "error", err)
	}
}
