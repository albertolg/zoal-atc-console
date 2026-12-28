package runwayinuse

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A departure whose SID turns to neither side takes the parallel that the ones that do
// turn use least.
//
// At Denver two departures in three of those with a side turn to 34R, and the ones
// without got it too, as the nearest: 124 of 188 in the three hours of kden/3. They go
// straight ahead beside whoever turns away, so either runway will do for them.
//
// What is used least is read from the recorded days the console flies its traffic from,
// and never from who is taxiing now: it is the same on every console, after a restart
// and on every report of one aircraft. A field the timetable has nobody departing from
// has no traffic to spread, and there the departure keeps the runway picked for it. It
// does too where its path would cross that of one leaving another of the parallels, as
// at Atlanta, and where moving them all would leave the busiest runway no less busy, as
// at Denver going south.

// Departing is how many of a field's recorded departures are of one kind.
type Departing struct {
	SID, Runway, AircraftType string
	Flights                   int
}

const (
	// spreadStands is how many of a field's stands stand for all of them, to say which
	// runway is nearest to how many.
	spreadStands = 30
	// apartNM is how far out the paths of departures off parallels are kept from
	// crossing.
	apartNM = 20.0
	// runwayHeadingDeg is how near a published heading is to the runway's course to be
	// the runway's own. It is in whole degrees, by the variation of the year it was
	// published in: taken as it is, one of two headings straight ahead crosses the other.
	runwayHeadingDeg = 3.0
)

// spread is what a flow's departures use of its runways, by the recorded days.
type spread struct {
	// turning is the departures a runway has whose SIDs turn to its side.
	turning map[string]float64
	// leaving is the SIDs flown off each runway once those without a side are moved. One
	// without a published SID is not in it: it goes where Departure turns it.
	leaving map[string]map[string]bool
	// evens is whether moving them leaves the busiest runway less busy.
	evens bool
}

// withoutASide is the runway of a departure whose SID turns to neither side.
func (d *departures) withoutASide(ctx context.Context, flowName string, query contract.RunwayQuery, sid *contract.Procedure,
	picked navdata.FlowRule, parallels []navdata.FlowRule) navdata.FlowRule {
	s := d.spreadOf(ctx, flowName)
	if s == nil || !s.evens {
		return picked
	}
	least, found := s.least(parallels)
	if !found || sameEnd(least.Runway, picked.Runway) || d.turnOff(ctx, sid, least.Runway) != 0 ||
		d.crosses(ctx, sid.Ident, least.Runway, s.leaving) || !d.taxisClear(*query.Position, picked.Runway, least.Runway) {
		return picked
	}
	return least
}

// least is the parallel the turning departures use least, or none where two are used
// alike.
func (s *spread) least(parallels []navdata.FlowRule) (navdata.FlowRule, bool) {
	least, found := navdata.FlowRule{}, false
	fewest := math.Inf(1)
	for _, use := range parallels {
		switch flights := s.turning[contract.NormalizeRunway(use.Runway)]; {
		case flights < fewest:
			least, fewest, found = use, flights, true
		case flights == fewest && !sameEnd(use.Runway, least.Runway):
			found = false
		}
	}
	return least, found
}

// spreadOf is a flow's spread, worked out the first time it is asked for. Nil where
// nothing recorded says.
func (d *departures) spreadOf(ctx context.Context, flowName string) *spread {
	if d.fields.config.Departures == nil {
		return nil
	}
	d.spreading.Lock()
	defer d.spreading.Unlock()
	if s, known := d.spread[flowName]; known {
		return s
	}
	recorded, err := d.fields.config.Departures(ctx, d.airport.ICAO)
	if err != nil {
		d.fields.log.Warn("recorded departures not read", "airport", d.airport.ICAO, "error", err)
		return nil
	}
	s := d.spreadBy(ctx, flowName, recorded)
	if ctx.Err() != nil {
		return nil
	}
	d.spread[flowName] = s
	return s
}

// leaver is recorded departures of one SID off one runway.
type leaver struct {
	sid     string
	runway  string
	flights float64
	// to is the runway they would be moved to, or empty.
	to string
}

func (d *departures) spreadBy(ctx context.Context, flowName string, recorded []Departing) *spread {
	stands := d.stands()
	if len(recorded) == 0 || len(stands) == 0 {
		return nil
	}
	alike := map[Departing]int{}
	for _, departing := range recorded {
		kind := departing
		kind.Flights, kind.AircraftType = 0, ""
		if d.fields.config.Classes != nil {
			kind.AircraftType = d.fields.config.Classes(ctx, departing.AircraftType)
		}
		alike[kind] += departing.Flights
	}
	s := &spread{turning: map[string]float64{}, leaving: map[string]map[string]bool{}}
	type straight struct {
		leaver
		parallels []navdata.FlowRule
		from      geo.Point
	}
	var leavers []leaver
	var straights []straight
	for kind, flights := range alike {
		sid, published := filedSID(d.airport, kind.SID)
		for _, stand := range stands {
			query := contract.RunwayQuery{Operation: contract.RunwayDeparture, Procedure: kind.SID, Runway: kind.Runway, Position: &stand}
			picked, found := pickUse(d.airport, flowName, query, kind.AircraftType, nil, nil)
			if !found {
				continue
			}
			parallels := parallelTo(d.airport, picked, usesFor(d.airport, flowName, unplanned(query), kind.AircraftType, nil))
			one := leaver{sid: kind.SID, flights: float64(flights) / float64(len(stands))}
			if published && len(parallels) > 1 && d.turnOff(ctx, sid, picked.Runway) == 0 {
				one.runway = contract.NormalizeRunway(picked.Runway)
				straights = append(straights, straight{one, parallels, stand})
				continue
			}
			one.runway = contract.NormalizeRunway(d.fields.onItsSide(ctx, d.airport, flowName, query, kind.AircraftType, picked).Runway)
			if published {
				s.turning[one.runway] += one.flights
			}
			leavers = append(leavers, one)
		}
	}
	for runway, flights := range s.turning {
		// Whole flights, so that adding them up in another order is no difference.
		s.turning[runway] = math.Round(flights)
	}
	for _, one := range straights {
		sid, _ := filedSID(d.airport, one.sid)
		if least, found := s.least(one.parallels); found && !sameEnd(least.Runway, one.runway) &&
			d.turnOff(ctx, sid, least.Runway) == 0 && d.taxisClear(one.from, one.runway, least.Runway) {
			one.to = contract.NormalizeRunway(least.Runway)
		}
		leavers = append(leavers, one.leaver)
	}

	// One that would cross another's path stays, and then others may cross its own.
	for again := true; again; {
		again = false
		s.leaving = map[string]map[string]bool{}
		for _, one := range leavers {
			runway := one.runway
			if one.to != "" {
				runway = one.to
			}
			if _, published := filedSID(d.airport, one.sid); !published {
				continue
			}
			if s.leaving[runway] == nil {
				s.leaving[runway] = map[string]bool{}
			}
			s.leaving[runway][one.sid] = true
		}
		stays := map[string]bool{}
		for i := range leavers {
			one := &leavers[i]
			if one.to == "" {
				continue
			}
			if _, asked := stays[one.sid+one.to]; !asked {
				stays[one.sid+one.to] = d.crosses(ctx, one.sid, one.to, s.leaving)
			}
			if stays[one.sid+one.to] {
				one.to, again = "", true
			}
		}
	}

	before, after := map[string]float64{}, map[string]float64{}
	for _, one := range leavers {
		before[one.runway] += one.flights
		if one.to != "" {
			after[one.to] += one.flights
		} else {
			after[one.runway] += one.flights
		}
	}
	s.evens = busiest(after) < busiest(before)
	return s
}

// busiest is the departures of the runway with the most, in whole flights.
func busiest(flights map[string]float64) float64 {
	most := 0.0
	for _, n := range flights {
		most = math.Max(most, math.Round(n))
	}
	return most
}

// stands is some of the field's gates, or of all its stands where it has no gates, as
// far apart in its list as they come.
func (d *departures) stands() []geo.Point {
	var gates, all []geo.Point
	for _, stand := range d.airport.Stands {
		at := geo.At(stand.LatitudeDeg, stand.LongitudeDeg)
		all = append(all, at)
		if stand.Kind == "gate" {
			gates = append(gates, at)
		}
	}
	if len(gates) == 0 {
		gates = all
	}
	if len(gates) <= spreadStands {
		return gates
	}
	some := make([]geo.Point, spreadStands)
	for i := range some {
		some[i] = gates[i*len(gates)/spreadStands]
	}
	return some
}

// crosses reports whether the path of a SID off one runway crosses that of one leaving
// another.
func (d *departures) crosses(ctx context.Context, ident, runway string, leaving map[string]map[string]bool) bool {
	path := d.path(ctx, ident, runway)
	for _, other := range slices.Sorted(maps.Keys(leaving)) {
		if sameEnd(other, runway) {
			continue
		}
		for sid := range leaving[other] {
			beside := d.path(ctx, sid, other)
			for i := 1; i < len(path); i++ {
				for j := 1; j < len(beside); j++ {
					if linesCross(path[i-1], path[i], beside[j-1], beside[j]) {
						return true
					}
				}
			}
		}
	}
	return false
}

// path is where a SID leads off a runway, for apartNM past its end.
func (d *departures) path(ctx context.Context, ident, runway string) []geo.Point {
	at, courseDeg, found := takeoffEnd(d.airport, contract.NormalizeRunway(runway))
	if !found {
		return nil
	}
	runwayDeg := courseDeg
	points, left := []geo.Point{at}, apartNM
	along := func(nm float64) {
		nm = math.Min(nm, left)
		at, left = at.Destination(courseDeg, nm), left-nm
		points = append(points, at)
	}
	sid, published := filedSID(d.airport, ident)
	if !published {
		return nil
	}
	for _, leg := range sid.Path(runway, "") {
		if left <= 0 || leg.Vectored() && leg.CourseDeg == 0 {
			break
		}
		if strings.TrimSpace(leg.Fix) != "" {
			fix, found, err := d.fields.dataset.Fix(ctx, leg.Fix, at.LatitudeDeg, at.LongitudeDeg)
			if err != nil || !found {
				break
			}
			to := geo.At(fix.LatitudeDeg, fix.LongitudeDeg)
			courseDeg = at.BearingTo(to)
			along(at.DistanceNM(to))
		} else if leg.CourseDeg > 0 {
			if variation, found, err := d.fields.dataset.Variation(ctx, at.LatitudeDeg, at.LongitudeDeg); err == nil && found {
				courseDeg = float64(leg.CourseDeg) + variation
			}
			if math.Abs(turned(runwayDeg, courseDeg)) < runwayHeadingDeg {
				courseDeg = runwayDeg
			}
			// How far a heading is flown is not published: a mile, or until a controller
			// turns it.
			if leg.Vectored() {
				break
			}
			along(1)
		}
	}
	if left > 0 {
		along(left)
	}
	return points
}
