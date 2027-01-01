package fleet

import (
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// The allowance (docs/architecture/traffic.md, "The bubble"): how many aircraft
// are flown around each real pilot. The fleet was one budget, given to whichever
// flights were nearest any pilot, so one busy pilot could hold all of it and a
// pilot at another field got none.
const (
	// sharedNM is how near two pilots are to share one allowance: their bubbles
	// overlap, and the same field's runways and channels work the traffic of
	// both.
	sharedNM = 2 * spawnNM
	// DefaultCeiling is the most flights one console flies at once, where it is given
	// none (-fleet-ceiling). Consoles that share the fleet fly this many each; where
	// they do not, one flies the whole of it. Redis is what fills first
	// (docs/architecture/traffic.md, "The bubble").
	DefaultCeiling = 300
)

// allowance is the room left around each group of pilots this tick.
type allowance struct {
	centres []motion.Point
	// group is the group each centre is in, flown how many aircraft each group
	// has, and each how many it may have.
	group []int
	flown []int
	each  int
	// shut is the groups nothing new is flown in here: another console's, or one
	// another console still has aircraft in (sharing.room).
	shut map[int]bool
	// total is how many are flown for every group together, under ceiling.
	total, ceiling int
}

// share divides the fleet between the pilots: fleetCap for each group of them,
// and less where that many for every group would pass the ceiling. Pilots within
// sharedNM of each other are one group, and so is a pilot and the field ahead of
// them. A ceiling of zero is DefaultCeiling.
func share(pilots []realPilot, ceiling int) *allowance {
	roots := rootsOf(pilots, func(_, _ *realPilot) float64 { return sharedNM })
	groups := map[int]bool{}
	for _, root := range roots {
		groups[root] = true
	}
	return newAllowance(pilots, roots, len(groups), ceiling, func(int) bool { return true })
}

// newAllowance is the room around pilots already in groups (rootsOf), for a console
// that flies so many of them. open is whether it may fly more in a group now.
func newAllowance(pilots []realPilot, roots []int, groups, ceiling int, open func(root int) bool) *allowance {
	if ceiling <= 0 {
		ceiling = DefaultCeiling
	}
	a := &allowance{ceiling: ceiling, centres: pilotPoints(pilots), group: roots, flown: make([]int, len(pilots)), shut: map[int]bool{}}
	for _, root := range roots {
		if !open(root) {
			a.shut[root] = true
		}
	}
	if groups > 0 {
		a.each = max(min(fleetCap, ceiling/groups), 1)
	}
	return a
}

// groupOf is the group of the pilot nearest p, however far, and false with no
// pilots. An aircraft an operator boarded far from everyone still takes room
// from somebody.
func (a *allowance) groupOf(p motion.Point) (int, bool) {
	best, nearest := -1, 0.0
	for i, c := range a.centres {
		if d := motion.DistanceNM(c, p); best < 0 || d < nearest {
			best, nearest = i, d
		}
	}
	if best < 0 {
		return 0, false
	}
	return a.group[best], true
}

// count is one more aircraft flown at p.
func (a *allowance) count(p motion.Point) {
	if g, ok := a.groupOf(p); ok {
		a.flown[g]++
		a.total++
	}
}

// has is whether another aircraft may be flown at p.
func (a *allowance) has(p motion.Point) bool {
	g, ok := a.groupOf(p)
	return ok && !a.shut[g] && a.total < a.ceiling && a.flown[g] < a.each
}

// take counts another aircraft at p where there is room for it.
func (a *allowance) take(p motion.Point) bool {
	if !a.has(p) {
		return false
	}
	a.count(p)
	return true
}

// nearbyNM is how far from one of its pilots another group's pilot can be and still
// have a say in an aircraft of this one's: both within hearDespawnNM of it.
const nearbyNM = 2*hearDespawnNM + crossedNM

// nearOpen is the pilots that have a say in what is flown around the open groups.
func (a *allowance) nearOpen(pilots []realPilot) []realPilot {
	if len(a.shut) == 0 {
		return pilots
	}
	var out []realPilot
	for _, p := range pilots {
		for i, centre := range a.centres {
			if !a.shut[a.group[i]] && motion.DistanceNM(centre, p.Position) <= nearbyNM {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// full is whether no group has room.
func (a *allowance) full() bool {
	if a.total >= a.ceiling {
		return true
	}
	for i, g := range a.group {
		if g == i && !a.shut[g] && a.flown[g] < a.each {
			return false
		}
	}
	return true
}
