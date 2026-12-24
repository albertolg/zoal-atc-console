package routing

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Arrival sectors (docs/architecture/traffic-flow.md, 3).
//
// A field that publishes several Arrival frequencies under one name —
// Toronto's 124.475, 125.4, 132.8 and 134.175 are all "TORONTO" — says
// nothing about which works which aircraft, so its names cannot split it. A
// real terminal splits its arrivals by the gate they come in over, the point
// a STAR's transitions converge on: Toronto's corner posts, IMEBA, RAGID and
// VIBLI to the northeast, LINNG to the southeast, NAKBO to the southwest and
// BOXUM to the northwest. The gates are published (CIFP), so they are the
// split: grouped around the field by the widest empty arcs between them, one
// group per position in published order, and an aircraft takes the gate
// nearest its own bearing from the field, which is the one it is coming over
// whether or not it filed the STAR.
//
// Which published frequency works which corner is not in any file this
// console reads. The assignment is the published order against the gates'
// order round the field: consistent on every console and every day, and
// nobody's real sectorisation.

// arrivalGate is one STAR's gate and its true bearing from the field.
type arrivalGate struct {
	Fix        string
	BearingDeg float64
}

// gateFixes is the gate of each of a field's STARs: the first fix of its
// common route, where its transitions converge, or, for a STAR with no common
// route, the first fix of its first enroute transition. Every other
// procedure kind is ignored. Duplicates are removed; the result is sorted.
// Never nil.
func gateFixes(procedures []contract.Procedure) []string {
	seen := map[string]bool{}
	fixes := make([]string, 0, len(procedures))
	first := func(procedure contract.Procedure, kind contract.SegmentKind) string {
		for _, segment := range procedure.Segments {
			if segment.Kind != kind {
				continue
			}
			for _, leg := range segment.Legs {
				if leg.Fix != "" {
					return leg.Fix
				}
			}
		}
		return ""
	}
	for _, procedure := range procedures {
		if procedure.Kind != contract.ProcedureSTAR {
			continue
		}
		fix := first(procedure, contract.SegmentCommon)
		if fix == "" {
			fix = first(procedure, contract.SegmentEnroute)
		}
		if fix != "" && !seen[fix] {
			seen[fix] = true
			fixes = append(fixes, fix)
		}
	}
	sort.Strings(fixes)
	return fixes
}

// angleBetween is the short way round 360.
func angleBetween(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	if d > 180 {
		d = 360 - d
	}
	return d
}

// gateSector is which of `positions` published positions works an aircraft
// at bearingDeg (true, from the field).
//
// The gates, in bearing order, are cut into min(positions, gates) groups at
// the widest empty arcs between neighbours round the circle, so a corner post's
// gates stay together. The groups are numbered by their first gate's bearing,
// counted from the widest arc of all, and group g is position g. An aircraft
// is in the group of the gate nearest its bearing. False with fewer than two
// positions or no gates. The gates slice is not modified.
func gateSector(gates []arrivalGate, positions int, bearingDeg float64) (int, bool) {
	if positions < 2 || len(gates) == 0 {
		return 0, false
	}
	sorted := append([]arrivalGate(nil), gates...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].BearingDeg != sorted[j].BearingDeg {
			return sorted[i].BearingDeg < sorted[j].BearingDeg
		}
		return sorted[i].Fix < sorted[j].Fix
	})
	n := len(sorted)
	groups := min(positions, n)
	// gap[i] is the empty arc after gate i, to the next round the circle.
	type arc struct {
		after int
		width float64
	}
	arcs := make([]arc, n)
	for i := range sorted {
		next := sorted[(i+1)%n].BearingDeg
		width := math.Mod(next-sorted[i].BearingDeg+360, 360)
		if n == 1 {
			width = 360
		}
		arcs[i] = arc{after: i, width: width}
	}
	widest := append([]arc(nil), arcs...)
	sort.SliceStable(widest, func(i, j int) bool {
		if widest[i].width != widest[j].width {
			return widest[i].width > widest[j].width
		}
		return widest[i].after < widest[j].after
	})
	cut := map[int]bool{}
	for _, a := range widest[:groups] {
		cut[a.after] = true
	}
	// Walk the circle from just past the widest arc, numbering groups.
	start := (widest[0].after + 1) % n
	group := make([]int, n)
	g := 0
	for k := range n {
		i := (start + k) % n
		group[i] = g
		if cut[i] && k < n-1 {
			g++
		}
	}
	nearest, best := 0, math.MaxFloat64
	for i, gate := range sorted {
		if d := angleBetween(gate.BearingDeg, bearingDeg); d < best {
			nearest, best = i, d
		}
	}
	return group[nearest], true
}

// Fixes finds a published fix by name, the one nearest a point: what an
// arrival gate's position is read from. The navdata dataset is one.
type Fixes interface {
	Fix(ctx context.Context, ident string, nearLatitude, nearLongitude float64) (navdata.Fix, bool, error)
}

// The dataset finds fixes, so a field it publishes is split by gate.
var _ Fixes = (*navdata.Dataset)(nil)

// byArrivalGate is the Arrival position an airborne aircraft is worked by at
// a field whose several Approach positions are published under one name, so
// that the names cannot split them: the one for the STAR gate it is coming
// over. Where the names do differ, they are the split, and this
// says nothing.
func (d *Directory) byArrivalGate(ctx context.Context, airport navdata.Airport, role contract.Role,
	candidates []contract.StationView, at contract.AircraftState) (contract.StationView, bool) {
	position := at.Position()
	if role != contract.RoleApproach || at.OnGround || !position.Usable() || !oneLabel(airport, candidates) {
		return contract.StationView{}, false
	}
	fixes, ok := d.fields.(Fixes)
	if !ok {
		return contract.StationView{}, false
	}
	field := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	var gates []arrivalGate
	for _, ident := range gateFixes(airport.Procedures) {
		fix, found, err := fixes.Fix(ctx, ident, airport.LatitudeDeg, airport.LongitudeDeg)
		if err != nil || !found {
			continue
		}
		gates = append(gates, arrivalGate{Fix: ident,
			BearingDeg: field.BearingTo(geo.At(fix.LatitudeDeg, fix.LongitudeDeg))})
	}
	sector, ok := gateSector(gates, len(candidates), field.BearingTo(geo.At(at.LatitudeDeg, at.LongitudeDeg)))
	if !ok {
		return contract.StationView{}, false
	}
	return candidates[sector], true
}

// oneLabel is whether every position is published under the same label: the
// source's own text, which is where a field writes a split ("Ground South",
// "APP 2"). The spoken name is not, because its place is Navigraph's call name
// for each channel. At O'Hare four Approach channels are all "APP", one is
// said "O'hare Approach" and the rest "Chicago Approach", and comparing those
// sent every arrival to the first channel however many positions were open.
// A channel whose label the airport does not publish falls back to the names.
func oneLabel(airport navdata.Airport, stations []contract.StationView) bool {
	labels := make([]string, 0, len(stations))
	for _, station := range stations {
		label, found := "", false
		for _, frequency := range airport.Frequencies {
			if frequency.Hz == station.FrequencyHz && strings.TrimSpace(frequency.Name) != "" {
				label, found = strings.TrimSpace(frequency.Name), true
				break
			}
		}
		if !found {
			return oneName(stations)
		}
		labels = append(labels, label)
	}
	for _, label := range labels[1:] {
		if !strings.EqualFold(label, labels[0]) {
			return false
		}
	}
	return true
}

// oneName is whether every position is published under the same name.
func oneName(stations []contract.StationView) bool {
	for _, station := range stations[1:] {
		if !strings.EqualFold(strings.TrimSpace(station.Name), strings.TrimSpace(stations[0].Name)) {
			return false
		}
	}
	return true
}
