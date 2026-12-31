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
	// DefaultCeiling is the most flights flown at once for every pilot together,
	// where the console is given none (-fleet-ceiling). One console flies the
	// whole fleet whatever number run, and Redis is what fills first: 287 flown
	// took half of its one thread and 469 four fifths (docs/architecture/traffic.md,
	// "The bubble").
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
	// total is how many are flown for every group together, under ceiling.
	total, ceiling int
}

// share divides the fleet between the pilots: fleetCap for each group of them,
// and less where that many for every group would pass the ceiling. Pilots within
// sharedNM of each other are one group, and so is a pilot and the field ahead of
// them. A ceiling of zero is DefaultCeiling.
func share(pilots []realPilot, ceiling int) *allowance {
	if ceiling <= 0 {
		ceiling = DefaultCeiling
	}
	a := &allowance{ceiling: ceiling, group: make([]int, len(pilots))}
	for i, p := range pilots {
		a.centres = append(a.centres, p.Position)
		a.group[i] = i
	}
	for i := range pilots {
		for j := range i {
			same := pilots[i].Flight != "" && pilots[i].Flight == pilots[j].Flight
			if !same && motion.DistanceNM(pilots[i].Position, pilots[j].Position) > sharedNM {
				continue
			}
			from, to := a.group[i], a.group[j]
			for k := range a.group {
				if a.group[k] == from {
					a.group[k] = to
				}
			}
		}
	}
	groups := map[int]bool{}
	for _, g := range a.group {
		groups[g] = true
	}
	a.flown = make([]int, len(pilots))
	if len(groups) > 0 {
		a.each = max(min(fleetCap, ceiling/len(groups)), 1)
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
	return ok && a.total < a.ceiling && a.flown[g] < a.each
}

// take counts another aircraft at p where there is room for it.
func (a *allowance) take(p motion.Point) bool {
	if !a.has(p) {
		return false
	}
	a.count(p)
	return true
}

// full is whether no group has room.
func (a *allowance) full() bool {
	if a.total >= a.ceiling {
		return true
	}
	for i, g := range a.group {
		if g == i && a.flown[g] < a.each {
			return false
		}
	}
	return true
}
