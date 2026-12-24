package fleet

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// routeFinder is what a filed route is resolved with: the fix of a name
// nearest a point, and the airports whose procedures it names.
type routeFinder interface {
	Fix(ctx context.Context, ident string, nearLatitude, nearLongitude float64) (navdata.Fix, bool, error)
	Airport(ctx context.Context, icao string) (*navdata.Airport, bool, error)
}

// routeEnds is where a filed route begins and ends: the fields whose
// departure and arrival procedures it may name, and the runways the flight
// used there. A runway left empty flies the procedure's common route alone.
type routeEnds struct {
	Origin, Destination            string
	DepartureRunway, ArrivalRunway string
}

// maxRouteLegNM is the longest leg a resolved route point may be from the
// point before it. A name navdata places further away than this is another
// fix of the same name somewhere else in the world, not the one filed.
const maxRouteLegNM = 1200

// filedRouteFixes is an AI flight's filed route as places, in order: each
// token of the route string that navdata knows as a fix or navaid, looked up
// nearest the point before it, starting from the origin. A departure
// procedure the origin publishes, or an arrival the destination does, is its
// fixes: off the runway the flight used and onto the transition the route
// names beside it, the fix after a departure and the one before an arrival.
// DCT, an airway and anything else that is not a place are passed over, and a
// planner's "/N0450F350" suffix is dropped. Empty when nothing in the route is
// a place.
//
// A SimBrief plan carries its navlog's coordinates; a timetable's route is a
// string, and without this the dashboard draws origin to destination and the
// aircraft flies the great circle between them. Without the procedures it
// flew "GOPUP4 HOCKE DCT WYNDE WYNDE2" out of Toronto as HOCKE, WYNDE and
// Chicago: straight off the field for HOCKE, and no arrival at the end.
func filedRouteFixes(ctx context.Context, finder routeFinder, from motion.Point, route string, ends routeEnds) []flightplan.Fix {
	if finder == nil {
		return nil
	}
	var tokens []string
	for token := range strings.FieldsSeq(strings.ToUpper(route)) {
		if ident, _, _ := strings.Cut(token, "/"); ident != "" && ident != "DCT" {
			tokens = append(tokens, ident)
		}
	}
	var fixes []flightplan.Fix
	near := from
	add := func(ident string, at motion.Point) {
		if motion.DistanceNM(near, at) > maxRouteLegNM {
			return
		}
		if n := len(fixes); n > 0 && fixes[n-1].Ident == ident {
			return
		}
		fixes = append(fixes, flightplan.Fix{Ident: ident, LatDeg: at.LatitudeDeg, LonDeg: at.LongitudeDeg})
		near = at
	}
	for i, ident := range tokens {
		if legs, found := procedureFixes(ctx, finder, ident, ends, tokens, i); found {
			for _, leg := range legs {
				add(leg.Ident, motion.At(leg.LatDeg, leg.LonDeg))
			}
			continue
		}
		fix, found, err := finder.Fix(ctx, ident, near.LatitudeDeg, near.LongitudeDeg)
		if err != nil || !found {
			continue
		}
		add(fix.Ident, motion.At(fix.LatitudeDeg, fix.LongitudeDeg))
	}
	return fixes
}

// procedureFixes is the named procedure's fixes, where the route's first
// token is a departure its origin publishes or its last an arrival its
// destination does. A procedure leg that ends at an altitude or on a vector
// has no place and is passed over; a fix navdata cannot find fails the whole
// procedure, which is then not expanded.
func procedureFixes(ctx context.Context, finder routeFinder, name string, ends routeEnds, tokens []string, at int) ([]flightplan.Fix, bool) {
	var airport, runway, transition string
	var kind contract.ProcedureKind
	switch {
	case at == 0 && ends.Origin != "":
		airport, runway, kind = ends.Origin, ends.DepartureRunway, contract.ProcedureSID
		if len(tokens) > 1 {
			transition = tokens[1]
		}
	case at == len(tokens)-1 && ends.Destination != "":
		airport, runway, kind = ends.Destination, ends.ArrivalRunway, contract.ProcedureSTAR
		if at > 0 {
			transition = tokens[at-1]
		}
	default:
		return nil, false
	}
	field, found, err := finder.Airport(ctx, airport)
	if err != nil || !found {
		return nil, false
	}
	if procedure, found := filedProcedure(field.Procedures, kind, name); found {
		var fixes []flightplan.Fix
		for _, leg := range procedure.Path(runway, transition) {
			ident := strings.ToUpper(strings.TrimSpace(leg.Fix))
			if ident == "" || leg.Missed {
				continue
			}
			fix, found, err := finder.Fix(ctx, ident, field.LatitudeDeg, field.LongitudeDeg)
			if err != nil || !found {
				return nil, false
			}
			fixes = append(fixes, flightplan.Fix{Ident: fix.Ident, LatDeg: fix.LatitudeDeg, LonDeg: fix.LongitudeDeg})
		}
		return fixes, len(fixes) > 0
	}
	return nil, false
}

// filedProcedure is the procedure of that kind a route names: the one with
// its name, or else the one revision of it the field publishes. A procedure
// is revised by its number, and a route recorded against one cycle names the
// revision of that cycle: the timetable filed Chicago's WYNDE2, and the
// simulator's current data publishes WYNDE3. Two revisions of one name, or
// none, is no procedure.
func filedProcedure(procedures []contract.Procedure, kind contract.ProcedureKind, name string) (contract.Procedure, bool) {
	var revised []contract.Procedure
	base, numbered := unrevised(name)
	for _, procedure := range procedures {
		if procedure.Kind != kind {
			continue
		}
		if strings.EqualFold(procedure.Ident, name) {
			return procedure, true
		}
		if other, ok := unrevised(procedure.Ident); numbered && ok && strings.EqualFold(other, base) {
			revised = append(revised, procedure)
		}
	}
	if len(revised) == 1 {
		return revised[0], true
	}
	return contract.Procedure{}, false
}

// unrevised is a procedure's name without its revision: WYNDE for WYNDE2,
// NAH for NAH3A. False for a name that carries no revision number.
func unrevised(ident string) (string, bool) {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	end := len(ident)
	if end > 0 && ident[end-1] >= 'A' && ident[end-1] <= 'Z' {
		end--
	}
	if end == 0 || ident[end-1] < '0' || ident[end-1] > '9' {
		return "", false
	}
	end--
	if end == 0 {
		return "", false
	}
	for i := 0; i < end; i++ {
		if ident[i] < 'A' || ident[i] > 'Z' {
			return "", false
		}
	}
	return ident[:end], true
}

// routePoints is a plan's fixes as the points the aircraft flies.
func routePoints(fixes []flightplan.Fix) []motion.Point {
	points := make([]motion.Point, 0, len(fixes))
	for _, fix := range fixes {
		points = append(points, motion.At(fix.LatDeg, fix.LonDeg))
	}
	return points
}
