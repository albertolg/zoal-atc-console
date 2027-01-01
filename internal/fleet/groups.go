package fleet

import (
	"maps"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// The groups the fleet is shared out by (docs/architecture/traffic.md, "Sharing the
// fleet"): pilots near enough to share one allowance, each group flown whole by one
// console. Every console works the groups out for itself, from the same pilots and
// from what the consoles say they hold, and the leases settle what they disagree on.
const (
	// partedNM is how far apart two pilots of one group go before they are two
	// groups: wider than sharedNM, so a pair near the line is not parted and joined
	// again with every mile.
	partedNM = sharedNM + 10
	// crossedNM is how much nearer to another group's pilot an aircraft has to be
	// than to its own's before it is that group's.
	crossedNM = 5.0
	// nobody is the one group there is where no pilot is: whoever holds it flies what
	// an operator boarded.
	nobody = "nobody"
)

// division is how the fleet is divided: the pilots, the groups they are in, and which
// group has each field.
type division struct {
	pilots []realPilot
	// roots is the group of each pilot, as the place of the group's first pilot, and
	// names the name of the group each of those begins.
	roots []int
	names map[int]string
	// fields is the group that already has aircraft on the ground at each field.
	fields map[string]string
}

// rootsOf puts pilots into groups: two within reach of each other are in one, and so
// is a pilot and the field ahead of them. It answers each pilot's group as the place
// of the group's first pilot.
func rootsOf(pilots []realPilot, reachNM func(a, b *realPilot) float64) []int {
	roots := make([]int, len(pilots))
	for i := range pilots {
		roots[i] = i
	}
	for i := range pilots {
		for j := range i {
			a, b := &pilots[i], &pilots[j]
			same := a.Flight != "" && a.Flight == b.Flight
			if roots[i] == roots[j] || !same && motion.DistanceNM(a.Position, b.Position) > reachNM(a, b) {
				continue
			}
			from, to := max(roots[i], roots[j]), min(roots[i], roots[j])
			for k := range roots {
				if roots[k] == from {
					roots[k] = to
				}
			}
		}
	}
	return roots
}

// divide works the groups out. was is the group each pilot was in as the consoles
// holding them say: two that were in one stay so until they are partedNM apart, and a
// group keeps its name while any of its pilots is left.
func divide(pilots []realPilot, was map[string]string, fields map[string]string) *division {
	d := &division{pilots: pilots, fields: fields, names: map[int]string{}}
	d.roots = rootsOf(pilots, func(a, b *realPilot) float64 {
		if before := was[a.Flight]; before != "" && before == was[b.Flight] {
			return partedNM
		}
		return sharedNM
	})
	members := map[int][]string{}
	for i, root := range d.roots {
		if id := pilots[i].Flight; !slices.Contains(members[root], id) {
			members[root] = append(members[root], id)
		}
	}
	if len(members) == 0 {
		d.names[0] = nobody
		return d
	}
	for _, ids := range members {
		slices.Sort(ids)
	}
	taken := map[string]bool{}
	for name, root := range heirs(members, was) {
		taken[name] = true
		if have, named := d.names[root]; !named || name < have {
			d.names[root] = name
		}
	}
	for _, root := range slices.Sorted(maps.Keys(members)) {
		if _, named := d.names[root]; named {
			continue
		}
		name := members[root][0]
		for _, id := range members[root] {
			if !taken[id] {
				name = id
				break
			}
		}
		for taken[name] {
			name += "~"
		}
		taken[name] = true
		d.names[root] = name
	}
	return d
}

// heirs is which group each name goes to now: the one with the most of the pilots it
// stood for, and between two with as many, the one with the first of them.
func heirs(members map[int][]string, was map[string]string) map[string]int {
	type claim struct {
		count int
		first string
	}
	best, out := map[string]claim{}, map[string]int{}
	for root, ids := range members {
		have := map[string]claim{}
		for _, id := range ids {
			if name := was[id]; name != "" {
				c := have[name]
				if c.count++; c.first == "" {
					c.first = id
				}
				have[name] = c
			}
		}
		for name, c := range have {
			if b, found := best[name]; !found || c.count > b.count || c.count == b.count && c.first < b.first {
				best[name], out[name] = c, root
			}
		}
	}
	return out
}

// groups is every group's name, in order.
func (d *division) groups() []string {
	return slices.Sorted(maps.Values(d.names))
}

// members is the pilots of a group.
func (d *division) members(name string) []string {
	var out []string
	for i, root := range d.roots {
		if id := d.pilots[i].Flight; d.names[root] == name && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// nearest is the group whose pilot is nearest a point, and how near the nearest pilot
// of each group is.
func (d *division) nearest(at motion.Point) (string, map[string]float64) {
	if len(d.pilots) == 0 {
		return nobody, nil
	}
	best, near := "", map[string]float64{}
	for i, root := range d.roots {
		name, miles := d.names[root], motion.DistanceNM(d.pilots[i].Position, at)
		if have, found := near[name]; !found || miles < have {
			near[name] = miles
		}
	}
	for _, name := range slices.Sorted(maps.Keys(near)) {
		if best == "" || near[name] < near[best] {
			best = name
		}
	}
	return best, near
}

// belongs is the group an aircraft is in: the one it was in, until another's pilot is
// crossedNM nearer. What is on the ground goes by its field, all of it together, so
// that one console flies every aircraft taxiing there.
func (d *division) belongs(w *whereabouts) string {
	was := w.Group
	if w.Field != "" {
		was = d.fields[w.Field]
	}
	best, near := d.nearest(w.At)
	if miles, still := near[was]; still && miles-near[best] < crossedNM {
		return was
	}
	return best
}
