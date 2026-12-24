package navdata

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A runway is numbered for its magnetic bearing, and magnetic north moves, so
// every few decades one is renumbered. The simulator's scenery is not part of
// a navigation cycle and keeps the old number, the way it keeps an airport's
// old identifier (renames.go).
//
// Tuxtla Gutiérrez's runway is 15/33 in the cycle, on the charts and in the
// aircraft's own database, and 14/32 in apt.dat. On 16 and 17 December 2026
// N508SB was vectored for "runway three two" there and cleared for takeoff on
// it. The wrong number was the smaller half of it. Approaches, departures and
// localizers come from the cycle and are found by runway name, so the field
// had none: a pilot who could have flown the ILS to 33 was given a visual.
// On cycle 2612 it was 799 runways at 747 airports.
//
// So the runway takes the cycle's number, and keeps the scenery's as Former on
// each end, because the signs in the simulator still say it and a pilot may
// read one out.

const (
	// renumberEndMeters is how far apart the two sources may place a runway's
	// threshold and still mean one runway. One of them is often the displaced
	// threshold, or the pavement before it was extended.
	renumberEndMeters = 300
	// renumberLateralMeters is how far the cycle's threshold may be from the
	// scenery's centreline. A parallel runway is further away than this.
	renumberLateralMeters = 45
)

// ReadNavigraphRunways reads every runway the export publishes, by airport.
func ReadNavigraphRunways(ctx context.Context, path string) (map[string][]contract.Runway, error) {
	db, err := openNavigraph(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(a.ident, ''),
		       COALESCE(p.name, ''), COALESCE(p.laty, 0), COALESCE(p.lonx, 0),
		       COALESCE(s.name, ''), COALESCE(s.laty, 0), COALESCE(s.lonx, 0)
		FROM runway r
		JOIN airport a ON a.airport_id = r.airport_id
		JOIN runway_end p ON p.runway_end_id = r.primary_end_id
		JOIN runway_end s ON s.runway_end_id = r.secondary_end_id
		ORDER BY r.runway_id`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read runways: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]contract.Runway{}
	for rows.Next() {
		var airport string
		var first, second contract.RunwayEnd
		if err := rows.Scan(&airport, &first.Ident, &first.LatitudeDeg, &first.LongitudeDeg,
			&second.Ident, &second.LatitudeDeg, &second.LongitudeDeg); err != nil {
			return nil, fmt.Errorf("navdata: read runways: %w", err)
		}
		airport = strings.ToUpper(strings.TrimSpace(airport))
		if airport == "" {
			continue
		}
		out[airport] = append(out[airport], contract.Runway{Ends: []contract.RunwayEnd{first, second}})
	}
	return out, rows.Err()
}

// RenumberRunways gives each of a field's runways the number the cycle
// publishes for the same pavement, and returns how many changed.
//
// The pavement is matched by where it is, and renumbered only when everything
// says that is what happened:
//   - both ends differ by one, in the same direction, with the same letter;
//   - the new number is on no other runway in the scenery, and the old one on
//     none in the cycle, so neither name can mean two runways;
//   - every parallel moves with it.
//
// Anything else is two sources disagreeing about the field, and the scenery,
// which is the pavement the aircraft is on, stands.
func RenumberRunways(airport *Airport, published []contract.Runway) int {
	matched := matchRunways(airport.Surface.Runways, published)
	inScenery, inCycle := endNames(airport.Surface.Runways), endNames(published)

	moved := map[int][2]string{}
	for i, runway := range airport.Surface.Runways {
		names, found := matched[i]
		if !found {
			continue
		}
		step := renumberedBy(runway.Ends[0].Ident, names[0])
		if step == 0 || step != renumberedBy(runway.Ends[1].Ident, names[1]) {
			continue
		}
		if inScenery[names[0]] || inScenery[names[1]] ||
			inCycle[contract.NormalizeRunway(runway.Ends[0].Ident)] || inCycle[contract.NormalizeRunway(runway.Ends[1].Ident)] {
			continue
		}
		moved[i] = names
	}
	// Parallels are one number: 13L beside 14R is a field nobody publishes.
	held := map[string]bool{}
	for i, runway := range airport.Surface.Runways {
		if _, moves := moved[i]; !moves {
			for _, end := range runway.Ends {
				held[runwayNumber(end.Ident)] = true
			}
		}
	}
	current := map[string]string{}
	count := 0
	for i := range airport.Surface.Runways {
		names, moves := moved[i]
		runway := &airport.Surface.Runways[i]
		if !moves || held[runwayNumber(runway.Ends[0].Ident)] || held[runwayNumber(runway.Ends[1].Ident)] {
			continue
		}
		for j := range runway.Ends {
			end := &runway.Ends[j]
			current[contract.NormalizeRunway(end.Ident)] = names[j]
			end.Former, end.Ident = end.Ident, names[j]
		}
		count++
	}
	if count > 0 {
		renameRunwayUses(airport, current)
	}
	return count
}

// renameRunwayUses carries the new numbers to everything else at the field
// that names a runway: its hold lines, the pavement segments of its taxi
// graph, and its wind flows.
func renameRunwayUses(airport *Airport, current map[string]string) {
	rename := func(name string) string {
		parts := strings.Split(name, "/")
		for i, part := range parts {
			if now, moved := current[contract.NormalizeRunway(part)]; moved {
				parts[i] = now
			}
		}
		return strings.Join(parts, "/")
	}
	for i := range airport.Surface.Nodes {
		if node := &airport.Surface.Nodes[i]; node.Kind == contract.SurfaceRunwayHold {
			node.Runway = rename(node.Runway)
		}
	}
	for i := range airport.Surface.Edges {
		if edge := &airport.Surface.Edges[i]; edge.OnRunway {
			edge.Taxiway = rename(edge.Taxiway)
		}
	}
	for i := range airport.Flows {
		for j := range airport.Flows[i].Runways {
			rule := &airport.Flows[i].Runways[j]
			rule.Runway = rename(rule.Runway)
		}
	}
}

// matchRunways finds the published runway on each scenery runway's pavement,
// and returns its names in the order of the scenery runway's ends. A published
// runway two scenery runways match belongs to neither.
func matchRunways(scenery, published []contract.Runway) map[int][2]string {
	out := map[int][2]string{}
	claims := map[int][]int{}
	for i, runway := range scenery {
		if len(runway.Ends) != 2 {
			continue
		}
		best, bestMeters := -1, math.Inf(1)
		var names [2]string
		for j, candidate := range published {
			if len(candidate.Ends) != 2 {
				continue
			}
			for _, ends := range [][2]contract.RunwayEnd{
				{candidate.Ends[0], candidate.Ends[1]}, {candidate.Ends[1], candidate.Ends[0]},
			} {
				meters, same := samePavement(runway, ends)
				first, second := contract.NormalizeRunway(ends[0].Ident), contract.NormalizeRunway(ends[1].Ident)
				if same && meters < bestMeters && first != "" && second != "" {
					best, bestMeters, names = j, meters, [2]string{first, second}
				}
			}
		}
		if best >= 0 {
			out[i] = names
			claims[best] = append(claims[best], i)
		}
	}
	for _, claimants := range claims {
		if len(claimants) > 1 {
			for _, i := range claimants {
				delete(out, i)
			}
		}
	}
	return out
}

// samePavement reports whether two ends lie on a runway end for end, and how
// far out the worse of them is.
func samePavement(runway contract.Runway, ends [2]contract.RunwayEnd) (float64, bool) {
	from := runway.Ends[0].Position()
	alongX, alongY := from.OffsetMeters(runway.Ends[1].Position())
	length := math.Hypot(alongX, alongY)
	if length == 0 {
		return 0, false
	}
	worst := 0.0
	for i, end := range ends {
		x, y := from.OffsetMeters(end.Position())
		if math.Abs(x*alongY-y*alongX)/length > renumberLateralMeters {
			return 0, false
		}
		endPosition := runway.Ends[i].Position()
		worst = math.Max(worst, endPosition.SurfaceMeters(end.Position()))
	}
	return worst, worst <= renumberEndMeters
}

// renumberedBy is +1 or -1 where the second name is the first moved by one
// number, 36 being followed by 01, with the same letter, and zero otherwise.
func renumberedBy(old, now string) int {
	old, now = contract.NormalizeRunway(old), contract.NormalizeRunway(now)
	if len(old) < 2 || len(now) < 2 || old[2:] != now[2:] {
		return 0
	}
	from, errFrom := strconv.Atoi(old[:2])
	to, errTo := strconv.Atoi(now[:2])
	if errFrom != nil || errTo != nil {
		return 0
	}
	switch (to - from + 36) % 36 {
	case 1:
		return 1
	case 35:
		return -1
	}
	return 0
}

func runwayNumber(ident string) string {
	return strings.TrimRight(contract.NormalizeRunway(ident), "LCR")
}

func endNames(runways []contract.Runway) map[string]bool {
	names := map[string]bool{}
	for _, runway := range runways {
		for _, end := range runway.Ends {
			if name := contract.NormalizeRunway(end.Ident); name != "" {
				names[name] = true
			}
		}
	}
	return names
}
