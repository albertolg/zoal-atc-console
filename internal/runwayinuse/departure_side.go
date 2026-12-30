package runwayinuse

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A departure off parallel runways leaves from the side its SID turns to.
//
// Denver recorded its eastbound departures off 34L, and those westbound off 25 were
// given 34R as the nearest: nine pairs in ten crossed, and Tower held the second of
// each. So a departure whose SID turns right off the runway it would be given takes
// the right half of the parallels, and one that turns left the left half, as arrivals
// are shared out (side.go). It keeps its runway where that is in its half already.
//
// The side is read from the procedure the flight filed. Where the aircraft is says only
// whether it can taxi to the other runway without crossing one, which stays the same
// all the way to either: one that is taxiing keeps its runway. One whose SID has no side
// is given a runway in departure_spread.go.

const (
	// departureTurnDeg is how far off the runway's course a SID has to go for the
	// departure to have a side. Off the parallels of the fields flown so far, SIDs go
	// under 15 degrees or over 30 this near the runway.
	departureTurnDeg = 25.0
	// departureTurnNM is how far past the runway the turn may begin, as far as Tower
	// follows two departures to see whether they cross.
	departureTurnNM = 8.0
)

// onItsSide is the runway a departure is given: the one picked, or the nearest
// parallel to it that is on the side its SID turns to. The runway it planned gives
// way to that, and nothing else does: only a departure runway of the flow its class
// and its SID may use is taken, only where the SID turns the same way off it, and
// only where the aircraft reaches it without crossing a runway. One that filed no SID the
// field publishes is shared out instead (departure_share.go).
func (f *Fields) onItsSide(ctx context.Context, airport *navdata.Airport, flowName string, query contract.RunwayQuery,
	class string, picked navdata.FlowRule) navdata.FlowRule {
	if query.Position == nil {
		return picked
	}
	sid, filed := filedSID(airport, query.Procedure)
	if !filed {
		return f.departures(airport).shared(ctx, flowName, query, class, picked)
	}
	parallels := parallelTo(airport, picked, usesFor(airport, flowName, unplanned(query), class, nil))
	if len(parallels) < 2 {
		return picked
	}
	field := f.departures(airport)
	turn := field.turnOff(ctx, sid, picked.Runway)
	if turn == 0 {
		return field.withoutASide(ctx, flowName, query, sid, picked, parallels)
	}
	across, _, ordered := leftToRight(airport, parallels)
	if !ordered {
		return picked
	}
	// The nearest to the runway picked first: the inner one of the half.
	half := slices.Clone(across[len(across)/2:])
	if turn < 0 {
		half = slices.Clone(across[:(len(across)+1)/2])
		slices.Reverse(half)
	}
	if slices.ContainsFunc(half, func(use navdata.FlowRule) bool { return sameEnd(use.Runway, picked.Runway) }) {
		return picked
	}
	for _, use := range half {
		if field.turnOff(ctx, sid, use.Runway) == turn && field.taxisClear(*query.Position, picked.Runway, use.Runway) {
			return use
		}
	}
	return picked
}

// unplanned is the query of an aircraft that planned no runway.
func unplanned(query contract.RunwayQuery) contract.RunwayQuery {
	query.Runway = ""
	return query
}

// parallelTo is the uses on runways parallel to the one picked, itself among them.
func parallelTo(airport *navdata.Airport, picked navdata.FlowRule, uses []navdata.FlowRule) []navdata.FlowRule {
	_, pickedCourse, found := landing(airport, contract.NormalizeRunway(picked.Runway))
	if !found {
		return nil
	}
	return slices.DeleteFunc(uses, func(use navdata.FlowRule) bool {
		_, course, found := landing(airport, contract.NormalizeRunway(use.Runway))
		return !found || math.Abs(turned(pickedCourse, course)) > parallelDeg
	})
}

// filedSID is the departure procedure of that name, where the field publishes it.
func filedSID(airport *navdata.Airport, name string) (*contract.Procedure, bool) {
	name = strings.TrimSpace(name)
	for i := range airport.Procedures {
		if airport.Procedures[i].Kind == contract.ProcedureSID && strings.EqualFold(airport.Procedures[i].Ident, name) {
			return &airport.Procedures[i], true
		}
	}
	return nil, false
}

// readTurn is the way a SID clearly turns off a runway: 1 to the right, -1 to the
// left, and 0 where it goes nearly straight, turns further out, or publishes nothing
// to tell by.
func (f *Fields) readTurn(ctx context.Context, airport *navdata.Airport, sid *contract.Procedure, runway string) int {
	at, runwayCourse, found := takeoffEnd(airport, contract.NormalizeRunway(runway))
	if !found {
		return 0
	}
	flownNM := 0.0
	for _, leg := range sid.Path(runway, "") {
		if flownNM > departureTurnNM {
			return 0
		}
		course, known := 0.0, false
		if leg.Fix != "" {
			fix, found, err := f.dataset.Fix(ctx, leg.Fix, at.LatitudeDeg, at.LongitudeDeg)
			if err != nil || !found {
				return 0
			}
			to := geo.At(fix.LatitudeDeg, fix.LongitudeDeg)
			course, known = at.BearingTo(to), true
			flownNM += at.DistanceNM(to)
			at = to
		} else if leg.CourseDeg > 0 {
			variation, found, err := f.dataset.Variation(ctx, at.LatitudeDeg, at.LongitudeDeg)
			course, known = float64(leg.CourseDeg)+variation, err == nil && found
		}
		if off := turned(runwayCourse, course); known && math.Abs(off) >= departureTurnDeg {
			return int(math.Copysign(1, off))
		}
		if leg.Vectored() {
			// Wherever the controller sends it.
			return 0
		}
	}
	return 0
}

// takeoffEnd is where a departure off a runway end leaves the pavement, and the true
// course it leaves on.
func takeoffEnd(airport *navdata.Airport, ident string) (geo.Point, float64, bool) {
	_, course, found := landing(airport, ident)
	if !found {
		return geo.Point{}, 0, false
	}
	for _, runway := range airport.Surface.Runways {
		for i, end := range runway.Ends {
			if len(runway.Ends) == 2 && contract.NormalizeRunway(end.Ident) == ident {
				return runway.Ends[1-i].Position(), course, true
			}
		}
	}
	return geo.Point{}, 0, false
}

// turned is how far to the right a course is of another, negative to the left.
func turned(from, to float64) float64 { return math.Mod(to-from+540, 360) - 180 }
