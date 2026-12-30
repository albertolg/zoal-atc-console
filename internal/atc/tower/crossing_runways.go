package tower

import (
	"context"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Runways that cross.
//
// A departure does not begin its takeoff roll until an aircraft using a runway
// across its own has passed the intersection, or has landed and is clear of its
// runway or turning off before it (FAA JO 7110.65 3-9-8). An arrival does not
// cross its landing threshold until the same is so (3-10-4).
//
// A clearance cannot be seen, so the intersection is held in the runway authority
// under a key of its own. A departure takes it with its takeoff clearance, and an
// arrival at finalMeters rather than with its landing clearance, so that a
// departure can go in front of one farther out. Whoever has it keeps it until it is
// through, turning off or gone. An arrival still without it at goAroundMeters goes
// around. Nothing is taken back from a departure for this.
//
// All the intersections on a runway are taken or none, so no two aircraft each hold
// one that the other waits for.
//
// Runways that do not cross can have paths that do. A departure does not begin its roll
// either until an arrival whose final passes over its runway has gone over it (3-9-9).
// The same goes for a final that passes over its line within a mile of the end it is left
// by. The departure looks for the arrival and takes no hold, so no arrival goes around for
// it.
//
// An arrival that would come over the departure's path only after landing or going around
// holds it too, until it has landed and slowed down or has passed (3-9-9 c, 3-9-8).

const (
	// purposeIntersection names the authority the holds are under, beside the
	// field's own pavements.
	purposeIntersection = "crossing"
	// rollMetersPerSecond2 is how fast a departure gathers speed on its roll.
	// liningUpSeconds is what it needs before that from the hold line, and
	// spoolingUpSeconds from the runway.
	rollMetersPerSecond2 = 1.5
	liningUpSeconds      = 45.0
	spoolingUpSeconds    = 15.0
	// approachKts is the speed of an arrival that does not report one.
	approachKts = 140.0
	// turningOffDeg is how far off the runway's course a slow aircraft on it is
	// turning off.
	turningOffDeg = 20.0
	// departureEndMeters is the mile past the end of a runway within which another runway's
	// line over its own is a path across it.
	departureEndMeters = metersPerNauticalMile
)

// intersection is another runway laid across this one, and where.
type intersection struct {
	other contract.Runway
	at    geo.Point
}

// intersectionsOf is every runway of the field that crosses this one.
func intersectionsOf(surface contract.Surface, runway contract.Runway) []intersection {
	var found []intersection
	for _, other := range surface.Runways {
		if samePavement(other.Name(), runway.Name()) {
			continue
		}
		if at, crosses := meet(runway, other); crosses {
			found = append(found, intersection{other: other, at: at})
		}
	}
	return found
}

// meet is where two runways cross. Runways of which only the extended centrelines
// do have no such place.
func meet(a, b contract.Runway) (geo.Point, bool) {
	if len(a.Ends) != 2 || len(b.Ends) != 2 {
		return geo.Point{}, false
	}
	return linesCross(a.Ends[0].Position(), a.Ends[1].Position(), b.Ends[0].Position(), b.Ends[1].Position())
}

// linesCross is where the line between two places crosses the line between two others.
func linesCross(from, to, otherFrom, otherTo geo.Point) (geo.Point, bool) {
	ax, ay := from.OffsetMeters(to)
	bx, by := from.OffsetMeters(otherFrom)
	toX, toY := from.OffsetMeters(otherTo)
	dx, dy := toX-bx, toY-by
	area := ax*dy - ay*dx
	if area == 0 {
		return geo.Point{}, false
	}
	alongA, alongB := (bx*dy-by*dx)/area, (bx*ay-by*ax)/area
	if alongA < 0 || alongA > 1 || alongB < 0 || alongB > 1 {
		return geo.Point{}, false
	}
	return from.Destination(from.BearingTo(to), from.DistanceNM(to)*alongA), true
}

// stillToPass is the intersections ahead of this aircraft on its runway, and how far
// down it each one is. An aircraft with no position has them all ahead.
func stillToPass(surface contract.Surface, on pavement, ownship contract.AircraftState) []intersection {
	threshold, far, found := ends(on)
	if !found {
		return nil
	}
	start, position := threshold.Position(), ownship.Position()
	course := start.BearingTo(far.Position())
	var ahead []intersection
	for _, crossing := range intersectionsOf(surface, on.runway) {
		if position.Usable() && alongFrom(threshold, course, position) >= alongFrom(threshold, course, crossing.at) {
			continue
		}
		ahead = append(ahead, crossing)
	}
	return ahead
}

// takeIntersections takes every intersection this aircraft has still to pass. It
// answers with what is in the way where it may not have them, and then holds none. One
// it has passed in the air goes back.
func (m *Module) takeIntersections(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, purpose string) (contract.RunwayHold, bool) {
	ahead := stillToPass(surface, on, input.World.Ownship)
	for _, crossing := range ahead {
		standing, taken := m.holdIntersection(ctx, input, on, crossing, purpose)
		if taken {
			standing, taken = m.intersectionTraffic(ctx, input, surface, on, crossing, purpose)
		}
		if !taken {
			m.giveIntersections(ctx, input, surface, on)
			return standing, false
		}
	}
	m.giveAllBut(ctx, input, surface, on, ahead)
	return contract.RunwayHold{}, true
}

// keepIntersections renews what an aircraft on the ground has still to pass and gives
// back the rest. It reports false when another aircraft has one of them.
func (m *Module) keepIntersections(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, purpose string) bool {
	var keeping []intersection
	if purpose != purposeArrival || !turningOff(on, input.World.Ownship) {
		keeping = stillToPass(surface, on, input.World.Ownship)
	}
	all := true
	for _, crossing := range keeping {
		_, taken := m.holdIntersection(ctx, input, on, crossing, purpose)
		all = all && taken
	}
	m.giveAllBut(ctx, input, surface, on, keeping)
	return all
}

// giveIntersections gives back every intersection this flight has on a runway.
func (m *Module) giveIntersections(ctx context.Context, input contract.Input, surface contract.Surface, on pavement) {
	m.giveAllBut(ctx, input, surface, on, nil)
}

func (m *Module) giveAllBut(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, keeping []intersection) {
	if m.runways == nil {
		return
	}
	for _, crossing := range intersectionsOf(surface, on.runway) {
		if slices.ContainsFunc(keeping, func(kept intersection) bool { return kept.at == crossing.at }) {
			continue
		}
		facility, runway := intersectionKey(input.Station.Facility, on, crossing)
		_ = m.runways.Release(ctx, facility, runway, input.Flight.ID)
	}
}

// holdIntersection takes or renews one. Without an answer from the authority it is
// not taken.
func (m *Module) holdIntersection(ctx context.Context, input contract.Input, on pavement, crossing intersection, purpose string) (contract.RunwayHold, bool) {
	if m.runways == nil {
		return contract.RunwayHold{}, false
	}
	facility, runway := intersectionKey(input.Station.Facility, on, crossing)
	standing, taken, err := m.runways.Hold(ctx, contract.RunwayHold{
		Facility: facility, Runway: runway, FlightID: input.Flight.ID, Purpose: purpose,
		Until: input.Since().Add(departureHold),
	})
	if err != nil {
		return contract.RunwayHold{}, false
	}
	// The holder is on the other runway, which is what it is asked to give up.
	standing.Runway = contract.PavementName(crossing.other.Name())
	return standing, taken
}

// intersectionKey is one name for an intersection, whichever of its runways asks.
func intersectionKey(facility string, on pavement, crossing intersection) (string, string) {
	first, second := on.name, contract.PavementName(crossing.other.Name())
	if first > second {
		first, second = second, first
	}
	return facility + " " + purposeIntersection + " " + first, second
}

// intersectionTraffic is traffic on the other runway that has still to pass the
// intersection, whether or not this console cleared it. The answer has the form of a
// hold, for the aircraft in the way. An arrival waits only for what is on that runway
// or just off it. Which of two arrivals goes first is the authority's to say.
func (m *Module) intersectionTraffic(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, crossing intersection, purpose string) (contract.RunwayHold, bool) {
	other := pavement{runway: crossing.other, name: contract.PavementName(crossing.other.Name())}
	elevation, known := m.fieldElevation(ctx, input)
	view := byNow(other, m.landingHere(ctx, surface, other, input))
	for _, track := range view.World.Tracks {
		for i, threshold := range other.runway.Ends {
			far := other.runway.Ends[1-i]
			if meters, short := shortOfIt(other.runway, threshold, far, crossing.at, track); short && !overflying(track, elevation, known) {
				if purpose == purposeArrival && passesFirst(on, track, meters, input.World.Ownship) {
					continue
				}
				return contract.RunwayHold{Runway: other.name, FlightID: flightOf(track), Purpose: purposeDeparture}, false
			}
			if purpose != purposeDeparture {
				continue
			}
			if out, inbound := outOnFinal(threshold, far, track, finalLateralMeters); inbound &&
				out <= roomToGo(on, crossing.at, track, input.World.Ownship) {
				return contract.RunwayHold{Runway: other.name, FlightID: flightOf(track), Purpose: purposeArrival}, false
			}
		}
	}
	return contract.RunwayHold{}, true
}

// arrivalPath is a runway end whose line passes over the path of a departure off a runway
// that does not cross it, where, and how far before the threshold: less than nothing where
// an arrival comes there only after landing or going around.
type arrivalPath struct {
	runway         contract.Runway
	threshold, far contract.RunwayEnd
	at             geo.Point
	outMeters      float64
}

// arrivalPaths is every runway end a departure off this runway may not roll in front of an
// arrival to. Its line passes over this runway, or over the line of it within
// departureEndMeters of the end it is left by, somewhere from finalMeters before the
// threshold to departureEndMeters past the far end.
func arrivalPaths(surface contract.Surface, on pavement) []arrivalPath {
	from, to, found := ends(on)
	if !found {
		return nil
	}
	start := from.Position()
	course := start.BearingTo(to.Position())
	left := to.Position()
	left = left.Destination(course, departureEndMeters/metersPerNauticalMile)
	var paths []arrivalPath
	for _, other := range surface.Runways {
		if len(other.Ends) != 2 || samePavement(other.Name(), on.name) {
			continue
		}
		if _, cross := meet(on.runway, other); cross {
			continue
		}
		for i, threshold := range other.Ends {
			begins, far := threshold.Position(), other.Ends[1-i]
			landing := begins.BearingTo(far.Position())
			out := begins.Destination(landing+180, finalMeters/metersPerNauticalMile)
			beyond := far.Position()
			beyond = beyond.Destination(landing, departureEndMeters/metersPerNauticalMile)
			if at, cross := linesCross(start, left, out, beyond); cross {
				paths = append(paths, arrivalPath{
					runway: other, threshold: threshold, far: far, at: at,
					outMeters: -alongFrom(threshold, landing, at),
				})
			}
		}
	}
	return paths
}

// arrivalOverhead is an arrival that has still to pass over the path of a departure
// cleared now. One far enough out for the departure to be through first does not hold it,
// by the same measure as where runways cross: that is the gap it has in a stream of them.
//
// One that comes there only after landing or going around is measured to its threshold, as
// where runways cross, and holds the departure until it has slowed down or passed.
func (m *Module) arrivalOverhead(ctx context.Context, input contract.Input, surface contract.Surface, on pavement) (contract.RunwayHold, bool) {
	elevation, known := m.fieldElevation(ctx, input)
	for _, path := range arrivalPaths(surface, on) {
		other := pavement{runway: path.runway, name: contract.PavementName(path.runway.Name()), spoken: path.threshold.Ident}
		for _, track := range byNow(other, m.landingHere(ctx, surface, other, input)).World.Tracks {
			standing := contract.RunwayHold{Runway: other.name, FlightID: flightOf(track), Purpose: purposeArrival}
			out, inbound := outOnFinal(path.threshold, path.far, track, finalLateralMeters)
			room := roomToGo(on, path.at, track, input.World.Ownship)
			if path.outMeters >= 0 {
				if left := out - path.outMeters; inbound && left > 0 && left <= room {
					return standing, true
				}
				continue
			}
			_, short := shortOfIt(path.runway, path.threshold, path.far, path.at, track)
			if inbound && out <= room || short && !overflying(track, elevation, known) {
				return standing, true
			}
		}
	}
	return contract.RunwayHold{}, false
}

// shortOfIt is an aircraft going down a runway from threshold, on it or low over it,
// that has not passed the intersection, and how far it has to go. One slower than a
// roll is lining up, or has landed and holds the intersection until it turns off.
func shortOfIt(runway contract.Runway, threshold, far contract.RunwayEnd, at geo.Point, track contract.Track) (float64, bool) {
	start := threshold.Position()
	course := start.BearingTo(far.Position())
	if track.Motion != contract.MotionMoving || track.OnGround && !rolling(track) ||
		angleBetween(track.GroundTrackDeg, course) > establishedDeg {
		return 0, false
	}
	down := alongFrom(threshold, course, track.Position())
	left := alongFrom(threshold, course, at) - down
	off, measurable := offCentreline(runway, track.Position())
	return left, measurable && off <= occupiedMeters && down >= 0 && left > 0
}

// passesFirst is an aircraft in the air that will be through the intersection before
// this arrival is at its threshold.
func passesFirst(on pavement, track contract.Track, meters float64, arrival contract.AircraftState) bool {
	out := outFrom(on, arrival)
	return !track.OnGround && track.GroundspeedKts > 0 && arrival.GroundspeedKts > 0 &&
		meters/track.GroundspeedKts < out/arrival.GroundspeedKts
}

// roomToGo is how far out an arrival to the other runway has to be for a departure to
// be through the intersection before that arrival would be sent around for it.
func roomToGo(on pavement, at geo.Point, arrival contract.Track, ownship contract.AircraftState) float64 {
	threshold, far, found := ends(on)
	if !found {
		return finalMeters
	}
	start, position := threshold.Position(), ownship.Position()
	course := start.BearingTo(far.Position())
	roll, seconds := alongFrom(threshold, course, at), liningUpSeconds
	if position.Usable() {
		roll -= max(0, alongFrom(threshold, course, position))
		if meters, measurable := metersFromRunway(on.runway, ownship); measurable && meters <= onTheRunwayMeters {
			seconds = spoolingUpSeconds
		}
	}
	seconds += math.Sqrt(2 * max(0, roll) / rollMetersPerSecond2)
	kts := arrival.GroundspeedKts
	if kts <= 0 {
		kts = approachKts
	}
	return max(finalMeters, goAroundMeters+kts*metersPerNauticalMile/3600*seconds)
}

// turningOff is an aircraft that has landed and is leaving its runway: over the edge
// of it, or slow and turned away from it.
func turningOff(on pavement, ownship contract.AircraftState) bool {
	threshold, far, found := ends(on)
	off, measurable := offCentreline(on.runway, ownship.Position())
	if !found || !measurable {
		return false
	}
	course := ownship.HeadingDeg
	if ownship.GroundTrackKnown {
		course = ownship.GroundTrackDeg
	}
	start := threshold.Position()
	return off > halfWidthMeters(on.runway) ||
		ownship.GroundspeedKts > stoppedKts && ownship.GroundspeedKts < rollingKts &&
			angleBetween(course, start.BearingTo(far.Position())) >= turningOffDeg
}

// takeForDeparture takes the runway and its intersections for a takeoff clearance, and
// its turn among the departures off other runways.
func (m *Module) takeForDeparture(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, initial initialHeading) (contract.RunwayHold, bool, string) {
	if standing, free := m.takeTurn(ctx, input, surface, on, initial); !free {
		return standing, false, reasonDepartureAcross
	}
	if arrival, overhead := m.arrivalOverhead(ctx, input, surface, on); overhead {
		m.forget(ctx, input, recordDeparting, on.spoken)
		return arrival, false, "arrival_over_its_path"
	}
	if standing, free := m.takeIntersections(ctx, input, surface, on, purposeDeparture); !free {
		m.forget(ctx, input, recordDeparting, on.spoken)
		return standing, false, "crossing_runway_in_use"
	}
	standing, taken, reason := m.take(ctx, input, on, purposeDeparture, departureHold)
	if !taken {
		m.forget(ctx, input, recordDeparting, on.spoken)
		m.giveIntersections(ctx, input, surface, on)
	}
	return standing, taken, reason
}

// intersectionsToLand takes the intersections for an arrival inside finalMeters. One
// farther out, or with no position, is not asked for them yet.
func (m *Module) intersectionsToLand(ctx context.Context, input contract.Input, surface contract.Surface, on pavement) (contract.RunwayHold, bool) {
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable || meters > finalMeters || input.World.Ownship.OnGround {
		return contract.RunwayHold{}, true
	}
	return m.takeIntersections(ctx, input, surface, on, purposeArrival)
}

// intersectionTaken acts on an arrival inside finalMeters that cannot have an
// intersection: it is sent around at goAroundMeters. An aircraft in distress asks the
// one in the way to make room first. The second return is false with nothing to say.
func (m *Module) intersectionTaken(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement, standing contract.RunwayHold) (contract.Outcome, bool, error) {
	if state.Emergency != nil {
		rec.blocker, rec.blockedOn = standing.FlightID, standing.Runway
		m.makeRoom(rec, input, *state.Emergency)
	}
	meters, _ := metersFromRunway(on.runway, input.World.Ownship)
	if state.GoAroundIssued || meters > goAroundMeters || !input.OnFrequency() {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventGoAroundIssued, goAroundIssued{
		Runway: on.spoken, Reason: "crossing_runway_in_use", Traffic: standing.FlightID,
	})
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: state.HoldsPavement, Reason: "go_around"})
	}
	out, err := rec.instruct(input, contract.CategorySafetyAlert,
		goAroundWords(input.Flight.Callsign, spokenReason(standing.Purpose)), goAround())
	return out, true, err
}
