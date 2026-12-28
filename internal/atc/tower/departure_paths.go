package tower

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Departures off other runways.
//
// Departures off two runways may go at the same time only where their courses
// diverge (FAA JO 7110.65 5-8-3). Where the courses cross, the second goes when
// the first has passed the place they do. The course is the one each aircraft is
// cleared to fly: the heading given with its takeoff clearance, its departure
// procedure, or the runway heading to four hundred feet and then the first fix on
// its route (5-8-3 NOTE, AIM 5-2-9). Parallel runways less than 2,500 feet apart
// are one runway for this (5-8-3 a), and wakeAhead separates two departures off
// them once the first is in the air.
//
// Off parallels farther apart than that, courses that do not cross still have to turn
// apart by fifteen degrees within two miles of the runway (5-8-3 b). Where they do not, or
// where nothing says which way one of them turns, the second waits until the first is as
// far ahead as it would have to be off one runway. The ten degrees 5-8-3 c gives two RNAV
// departures are not used: a procedure here does not say that it is one.
//
// An aircraft that has been cleared and has not begun to roll cannot be told from
// one that is waiting, so each departure is noted in the runway authority, under
// names of its own beside the field's pavements: departing from its takeoff
// clearance until it is in the air, and departed for a minute after that. By then
// it is some four miles out, and an aircraft cleared behind it is a minute from
// being in the air itself.
//
// An aircraft waits only for others that already have their clearance. Waiting, it
// has the next turn, and nobody whose course crosses its own is cleared in front
// of it, so a stream off another runway cannot keep it there. A departure that does
// not go is waited for until it has heard that its clearance is taken back
// (departure_standing.go). Where nothing says it heard the clearance, it is not given
// that again in front of one whose turn it is.

const (
	recordDeparting = "departing"
	recordDeparted  = "departed"
	recordNext      = "next to depart"
	// wholeField is the runway the next turn is held under. The authority names
	// only runways, and this one is for them all.
	wholeField = "1"

	// departedFor is how long a departure in the air is still one to wait for.
	departedFor = time.Minute
	// nextTurnHold is how long the next turn is kept without being renewed: an
	// aircraft that has something else to wait for lets the others go.
	nextTurnHold = 20 * time.Second
	// askingHold is how long a name is held only to read who has it.
	askingHold = 5 * time.Second

	// reasonDepartureAcross is a takeoff clearance refused for a departure off
	// another runway.
	reasonDepartureAcross = "departure_across_its_course"

	// courseLookNM is how much of a departure's course is compared.
	courseLookNM = 8
	// turnNM is how far past the end of the runway a departure reaches the four
	// hundred feet it turns at, and climbFtPerNM what it climbs after that.
	turnNM       = 0.5
	climbFtPerNM = 500
	// turnStepDeg and turnStepNM are five seconds of a standard rate turn.
	turnStepDeg = 15
	turnStepNM  = climbOutKts * 5 / 3600
	// headingNM is how far a heading given with the takeoff clearance is flown before
	// Departure turns the aircraft toward its route.
	headingNM = 2
	// interceptNM stands in for a leg that ends where it meets another course.
	interceptNM = 2
	// courseFromFixNM is how much of the course published to a fix is looked at.
	courseFromFixNM = 30
	// climbOutKts is the speed of a departure over its first miles.
	climbOutKts = 200.0
	// passingSeconds is how long after another a departure may come to a place where
	// their courses cross: three miles, and what the times are uncertain by.
	passingSeconds = 70.0
	// immediatelyNM is how far past the end of the runway a turn made immediately after
	// departure has begun.
	immediatelyNM = 2.0
	// stillApartNM is how far past the end of the runway two courses that turned apart
	// have to be apart still.
	stillApartNM = 4.0
	// closeParallelMeters is 2,500 feet.
	closeParallelMeters = 762
)

// takeTurn notes this departure for the others, where no departure off another
// runway is in its way. It answers with the one that is.
func (m *Module) takeTurn(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, initial initialHeading) (contract.RunwayHold, bool) {
	if len(surface.Runways) < 2 {
		return contract.RunwayHold{}, true
	}
	airport, _ := m.airport(ctx, input)
	courses, published := m.takeoffCourses(ctx, input.Station.Facility, airport, on, input.Flight.ID, initial)
	if next, found := m.recorded(ctx, input, recordNext, wholeField); found {
		if off, resolved := runwayFor(surface, State{}, next.Purpose, ""); resolved &&
			!samePavement(off.name, on.name) && m.inTheWay(ctx, input, airport, on, courses, published, off, next.FlightID, initialHeading{}) {
			next.Purpose = purposeDeparture
			return next, false
		}
	}
	// Noted before looking: of two cleared at the same moment, one sees the other.
	if standing, taken := m.record(ctx, input, recordDeparting, on.spoken, headingPurpose(initial), departureHold); !taken {
		standing.Purpose = purposeDeparture
		return standing, false
	}
	for _, runway := range surface.Runways {
		if samePavement(runway.Name(), on.name) {
			continue
		}
		for _, end := range runway.Ends {
			off := pavement{runway: runway, name: contract.PavementName(runway.Name()), spoken: end.Ident}
			for _, record := range []string{recordDeparting, recordDeparted} {
				standing, found := m.recorded(ctx, input, record, end.Ident)
				if !found || !m.inTheWay(ctx, input, airport, on, courses, published, off, standing.FlightID, headingFrom(standing.Purpose)) {
					continue
				}
				m.forget(ctx, input, recordDeparting, on.spoken)
				m.record(ctx, input, recordNext, wholeField, on.spoken, nextTurnHold)
				standing.Purpose = purposeDeparture
				return standing, false
			}
		}
	}
	m.forget(ctx, input, recordNext, wholeField)
	return contract.RunwayHold{}, true
}

// keepTurn renews the note of a departure that has its clearance and has not gone.
func (m *Module) keepTurn(ctx context.Context, input contract.Input, on pavement, initial initialHeading) {
	m.record(ctx, input, recordDeparting, on.spoken, headingPurpose(initial), departureHold)
}

// keepNextTurn keeps the next turn for an aircraft on the runway that waits for distance
// behind a departure off another one. Without it the other runway, whose next departure
// can have that distance sooner, would send one after another in front of it.
func (m *Module) keepNextTurn(ctx context.Context, input contract.Input, surface contract.Surface, on pavement, leader contract.Track) {
	for _, runway := range surface.Runways {
		if leader.FlightID == "" || samePavement(runway.Name(), on.name) {
			continue
		}
		for _, end := range runway.Ends {
			if gone, found := m.recorded(ctx, input, recordDeparted, end.Ident); found && gone.FlightID == leader.FlightID {
				m.record(ctx, input, recordNext, wholeField, on.spoken, nextTurnHold)
				return
			}
		}
	}
}

// takenOff notes a departure that is in the air, before its runway goes back.
func (m *Module) takenOff(ctx context.Context, input contract.Input, end string, initial initialHeading) {
	m.record(ctx, input, recordDeparted, end, headingPurpose(initial), departedFor)
}

// headingPurpose is a departure noted with the heading it was given, and headingFrom
// that heading: nobody else can read this position's clearances.
func headingPurpose(initial initialHeading) string {
	if initial.HeadingDeg <= 0 {
		return purposeDeparture
	}
	return fmt.Sprintf("%s heading %.0f", purposeDeparture, initial.TrueDeg)
}

func headingFrom(purpose string) initialHeading {
	var initial initialHeading
	if _, err := fmt.Sscanf(purpose, purposeDeparture+" heading %f", &initial.TrueDeg); err == nil {
		initial.HeadingDeg = assignableHeading(initial.TrueDeg)
	}
	return initial
}

// inTheWay is a departure off another runway that would be where the courses cross
// within passingSeconds of this one, or beside it on a course that does not diverge.
func (m *Module) inTheWay(ctx context.Context, input contract.Input, airport contract.Airport, on pavement, courses [][]geo.Point, known bool, off pavement, flightID string, initial initialHeading) bool {
	track, seen := trackOf(input, flightID)
	airborne := seen && !track.OnGround
	if !airborne && closeParallels(on, off) {
		return true
	}
	others, otherKnown := m.takeoffCourses(ctx, input.Station.Facility, airport, off, flightID, initial)
	if !(known && otherKnown && turnApart(on, courses, off, others)) && beside(on, courses, off, track, airborne) {
		return true
	}
	after := secondsToFly(off, contract.AircraftState{
		LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg, GroundspeedKts: track.GroundspeedKts,
	})
	if airborne {
		at := track.Position()
		for i := range others {
			others[i] = aheadOn(others[i], at)
		}
		others = append(others, []geo.Point{at, at.Destination(track.GroundTrackDeg, courseLookNM)})
		after = func(nm float64) float64 { return nm / max(track.GroundspeedKts, climbOutKts) * 3600 }
	}
	own := secondsToFly(on, input.World.Ownship)
	for _, course := range courses {
		if slices.ContainsFunc(others, func(other []geo.Point) bool { return meetWithin(course, own, other, after) }) {
			return true
		}
	}
	return false
}

// secondsToFly is how long an aircraft on the ground takes to be a distance along its
// course from the start of its runway.
func secondsToFly(on pavement, at contract.AircraftState) func(nm float64) float64 {
	threshold, far, _ := ends(on)
	start := threshold.Position()
	length := start.DistanceNM(far.Position())
	rolled, wait := 0.0, liningUpSeconds
	if position := at.Position(); position.Usable() {
		if meters, measurable := metersFromRunway(on.runway, at); measurable && meters <= onTheRunwayMeters {
			wait = spoolingUpSeconds
			if at.GroundspeedKts >= rollingKts {
				wait, rolled = 0, start.DistanceNM(position)
			}
		}
	}
	return func(nm float64) float64 {
		roll := func(nm float64) float64 { return math.Sqrt(2 * nm * metersPerNauticalMile / rollMetersPerSecond2) }
		return wait + roll(min(nm, length)) - roll(rolled) + max(0, nm-length)/climbOutKts*3600
	}
}

// meetWithin reports whether two aircraft come to a place where their courses cross
// within passingSeconds of each other, neither being past it yet.
func meetWithin(course []geo.Point, after func(nm float64) float64, other []geo.Point, otherAfter func(nm float64) float64) bool {
	flown := 0.0
	for i := 1; i < len(course); i++ {
		otherFlown := 0.0
		for j := 1; j < len(other); j++ {
			if at, cross := linesCross(course[i-1], course[i], other[j-1], other[j]); cross {
				seconds := otherAfter(otherFlown + at.DistanceNM(other[j-1]))
				if seconds >= 0 && math.Abs(after(flown+at.DistanceNM(course[i-1]))-seconds) < passingSeconds {
					return true
				}
			}
			otherFlown += other[j-1].DistanceNM(other[j])
		}
		flown += course[i-1].DistanceNM(course[i])
	}
	return false
}

// record notes this flight under a name of the runway authority, or answers who is
// noted there. Without an answer nobody is.
func (m *Module) record(ctx context.Context, input contract.Input, as, runway, purpose string, holdFor time.Duration) (contract.RunwayHold, bool) {
	if m.runways == nil {
		return contract.RunwayHold{}, false
	}
	standing, taken, err := m.runways.Hold(ctx, contract.RunwayHold{
		Facility: input.Station.Facility + " " + as, Runway: runway,
		FlightID: input.Flight.ID, Purpose: purpose, Until: input.Since().Add(holdFor),
	})
	if err != nil {
		return contract.RunwayHold{}, false
	}
	return standing, taken
}

func (m *Module) forget(ctx context.Context, input contract.Input, as, runway string) {
	if m.runways != nil {
		_ = m.runways.Release(ctx, input.Station.Facility+" "+as, runway, input.Flight.ID)
	}
}

// recorded is the other flight noted under a name. The authority says who has a
// name only to a flight that asks for it, so one that is free is given straight
// back.
func (m *Module) recorded(ctx context.Context, input contract.Input, as, runway string) (contract.RunwayHold, bool) {
	standing, taken := m.record(ctx, input, as, runway, purposeDeparture, askingHold)
	if taken {
		m.forget(ctx, input, as, runway)
		return contract.RunwayHold{}, false
	}
	return standing, standing.FlightID != "" && standing.Until.After(input.Since())
}

func trackOf(input contract.Input, flightID string) (contract.Track, bool) {
	for _, track := range input.World.Tracks {
		if track.FlightID == flightID {
			return track, true
		}
	}
	return contract.Track{}, false
}

// takeoffCourses is the line a departure flies from the start of its runway, as far
// as courseLookNM. One given a heading has two: Departure may leave it on the
// heading, or turn it toward its route. The second return is false where nothing says
// which way it turns, and the line is the runway's own.
func (m *Module) takeoffCourses(ctx context.Context, facility string, airport contract.Airport, on pavement, flightID string, initial initialHeading) ([][]geo.Point, bool) {
	threshold, far, found := ends(on)
	if !found {
		return nil, false
	}
	from, end := threshold.Position(), far.Position()
	line := flownLine{points: []geo.Point{from}, at: end, courseDeg: from.BearingTo(end)}
	line.along(line.courseDeg, turnNM)
	var courses [][]geo.Point
	known := initial.HeadingDeg > 0
	if initial.HeadingDeg > 0 {
		straight := line
		straight.points = slices.Clone(line.points)
		straight.along(initial.TrueDeg, courseLookNM)
		courses = append(courses, straight.points)
		line.along(initial.TrueDeg, headingNM)
	}
	var strip contract.Strip
	if m.strips != nil {
		if on, found, err := m.strips.Strip(ctx, flightID); err == nil && found && on.IssuedFrom(facility) {
			strip = on
		}
	}
	if ident := strings.TrimSpace(strip.DepartureProcedure); ident != "" {
		for _, procedure := range airport.Departures(on.spoken) {
			if strings.EqualFold(procedure.Ident, ident) {
				flown := m.flyProcedure(ctx, &line, procedure.Path(on.spoken, strip.DepartureTransition), airport)
				known = known || flown
				break
			}
		}
	} else if bearing, routed := m.routeBearing(ctx, strip, true, far); routed {
		line.along(bearing, courseLookNM)
		known = true
	}
	line.along(line.courseDeg, courseLookNM)
	return append(courses, line.points), known
}

// flyProcedure follows a departure procedure's legs, to the end or to a leg flown
// until the next controller says otherwise. It answers false for one it cannot follow
// that far.
func (m *Module) flyProcedure(ctx context.Context, line *flownLine, legs []contract.ProcedureLeg, airport contract.Airport) bool {
	followed := len(legs) > 0
	for i, leg := range legs {
		if leg.CourseDeg > 0 && headingOrCourseLeg(leg.Path) {
			course := math.Mod(float64(leg.CourseDeg)+airport.MagneticVariationDeg+360, 360)
			switch {
			case leg.Vectored():
				line.along(course, courseLookNM)
				return followed
			case leg.AltitudeFt > 0:
				line.along(course, (float64(leg.AltitudeFt)-airport.ElevationFt)/climbFtPerNM-line.flownNM)
			default:
				line.along(course, m.toTheNextCourse(ctx, line.at, course, legs[i+1:], airport))
			}
			continue
		}
		if leg.Fix == "" || m.fixes == nil {
			followed = false
			continue
		}
		fix, found, err := m.fixes.Fix(ctx, leg.Fix, line.at.LatitudeDeg, line.at.LongitudeDeg)
		if err != nil || !found {
			return false
		}
		if to := fix.Position(); line.at.DistanceNM(to) > turnNM {
			line.along(line.at.BearingTo(to), line.at.DistanceNM(to))
		}
	}
	return followed
}

// toTheNextCourse is how far an aircraft on a course flies until it meets the course
// published to the next leg's fix, or interceptNM where it does not meet one.
func (m *Module) toTheNextCourse(ctx context.Context, at geo.Point, courseDeg float64, then []contract.ProcedureLeg, airport contract.Airport) float64 {
	if len(then) == 0 || then[0].Path != "CF" || then[0].CourseDeg == 0 || m.fixes == nil {
		return interceptNM
	}
	fix, found, err := m.fixes.Fix(ctx, then[0].Fix, at.LatitudeDeg, at.LongitudeDeg)
	if err != nil || !found {
		return interceptNM
	}
	to := fix.Position()
	back := float64(then[0].CourseDeg) + airport.MagneticVariationDeg + 180
	meets, cross := linesCross(at, at.Destination(courseDeg, courseLookNM), to, to.Destination(back, courseFromFixNM))
	if !cross {
		return interceptNM
	}
	return at.DistanceNM(meets)
}

// flownLine is a line being drawn as an aircraft would fly it.
type flownLine struct {
	points    []geo.Point
	at        geo.Point
	courseDeg float64
	flownNM   float64
}

// along turns onto a course and follows it this far, or to courseLookNM from the
// end of the runway.
func (l *flownLine) along(courseDeg, nm float64) {
	for left := nm; left > 0 && l.flownNM < courseLookNM; {
		off, step := math.Mod(courseDeg-l.courseDeg+540, 360)-180, left
		if math.Abs(off) > turnStepDeg {
			off, step = math.Copysign(turnStepDeg, off), min(left, turnStepNM)
		}
		l.courseDeg = math.Mod(l.courseDeg+off+360, 360)
		step = min(step, courseLookNM-l.flownNM)
		l.at = l.at.Destination(l.courseDeg, step)
		l.points = append(l.points, l.at)
		l.flownNM += step
		left -= step
	}
}

// aheadOn is what is left of a course for an aircraft that has got this far.
func aheadOn(course []geo.Point, at geo.Point) []geo.Point {
	nearest, best := 0, math.Inf(1)
	for i := 1; i < len(course); i++ {
		if off := at.MetersFromSegment(course[i-1], course[i]); off < best {
			nearest, best = i, off
		}
	}
	if nearest == 0 {
		return nil
	}
	return append([]geo.Point{at}, course[nearest:]...)
}

// closeParallels reports runways used in one direction less than 2,500 feet apart.
func closeParallels(on, off pavement) bool {
	from, to, found := ends(on)
	otherFrom, otherTo, otherFound := ends(off)
	if !found || !otherFound {
		return false
	}
	start, otherStart := from.Position(), otherFrom.Position()
	if angleBetween(start.BearingTo(to.Position()), otherStart.BearingTo(otherTo.Position())) >= departureDivergingDeg {
		return false
	}
	apart, measurable := offCentreline(on.runway, otherStart)
	return measurable && apart < closeParallelMeters
}

// beside reports a departure off a parallel less than three miles away that is still on
// the ground, or not yet as far ahead as one off this runway has to be.
func beside(on pavement, courses [][]geo.Point, off pavement, track contract.Track, airborne bool) bool {
	from, to, found := ends(on)
	otherFrom, otherTo, otherFound := ends(off)
	if !found || !otherFound || len(courses) == 0 {
		return false
	}
	start, otherStart := from.Position(), otherFrom.Position()
	runway := start.BearingTo(to.Position())
	if angleBetween(runway, otherStart.BearingTo(otherTo.Position())) >= departureDivergingDeg {
		return false
	}
	if !airborne {
		apart, measurable := offCentreline(on.runway, otherStart)
		return !measurable || apart < departureRadarNM*metersPerNauticalMile
	}
	divergence := angleBetween(track.GroundTrackDeg, runway+turnedRight(courses[0], immediatelyNM+turnStepNM))
	return start.DistanceNM(track.Position()) < departureRadarMinimumNM(divergence)
}

// turnApart reports that every course off one of two parallels turns away from every
// course off the other, by the fifteen degrees and as soon as 5-8-3 asks, and does not
// turn back beside it.
func turnApart(on pavement, courses [][]geo.Point, off pavement, others [][]geo.Point) bool {
	from, to, _ := ends(on)
	otherFrom, _, _ := ends(off)
	start := from.Position()
	x, y := start.OffsetMeters(otherFrom.Position())
	runway := start.BearingTo(to.Position()) * math.Pi / 180
	away := 1.0
	if x*math.Cos(runway)-y*math.Sin(runway) > 0 {
		away = -1 // the other runway is on the right
	}
	for nm := immediatelyNM + turnStepNM; nm <= stillApartNM; nm += turnStepNM {
		for _, course := range courses {
			for _, other := range others {
				if away*(turnedRight(course, nm)-turnedRight(other, nm)) < departureDivergingDeg {
					return false
				}
			}
		}
	}
	return true
}

// turnedRight is how far right of its runway a departure has turned, this far past the
// end of it. A turn past half a circle is not taken for one the other way.
func turnedRight(course []geo.Point, nm float64) float64 {
	turned, flown := 0.0, turnNM
	for i := 2; i < len(course) && flown < nm; i++ {
		turned += math.Mod(course[i-1].BearingTo(course[i])-course[i-2].BearingTo(course[i-1])+540, 360) - 180
		flown += course[i-1].DistanceNM(course[i])
	}
	return turned
}
