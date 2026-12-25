package center

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The descent onto a published arrival, planned from the aircraft's own
// position rather than from a ring around the field.
//
// A STAR with published restrictions is cleared with them: "descend via the
// CANUC seven arrival" (FAA JO 7110.65 4-5-7, AIM 5-4-1). That is a route and a
// descent clearance in one, and makes every restriction on it the pilot's to
// meet. "Cleared via" with an assigned altitude would make none of them
// mandatory.
//
// It is said where the aircraft has to start down to meet them. For each
// restriction the aircraft is above, that is the miles a three-degree path
// needs to lose the difference, plus the miles flown at its groundspeed while
// the clearance is said, read back and acted on. Track miles are counted along
// the arrival, from the aircraft to its next fix and then fix to fix.

const (
	// milesPerThousandFt is a three-degree descent path.
	milesPerThousandFt = 3.0
	// descentLead is the time between the clearance and the aircraft actually
	// descending: said, read back, and the pilot starting down.
	descentLead = 2 * time.Minute
)

// arrivalPlan is the descent an arrival with published restrictions needs.
type arrivalPlan struct {
	procedure contract.Procedure
	// runway is the destination's landing runway it was planned for, where
	// known.
	runway string
	// dueInNM is how far the aircraft can fly before it must be told; zero or
	// less means now.
	dueInNM float64
	// landing is the runway transition said with the clearance, empty where
	// the runway is not known or the arrival has only one way to fly it.
	landing string
	// bottomFt is the lowest altitude published on the path that planned it,
	// which is where "descend via" takes the aircraft and what the next
	// controller is told it is descending to.
	bottomFt int
	// legs are the path that planned it, for drawing where it starts.
	legs []contract.ProcedureLeg
}

// saidRunway is the runway the clearance names the transition for, where it
// names one: the runway goes with the clearance only as the words said it.
func (p *arrivalPlan) saidRunway() string {
	if p.landing == "" {
		return ""
	}
	return p.runway
}

// descendViaWords is the clearance for an arrival and its published altitudes,
// with the runway transition it is to be flown by where the arrival has more
// than one.
func descendViaWords(callsign, procedure, landing string) contract.Words {
	words := line("descend_via_arrival", "procedure", spokenProcedure(procedure))
	if landing != "" {
		words = joined(", ", words, landingSaid(landing))
	}
	return address(callsign, then(words, "."))
}

// landingSaid is a runway transition kept in English with the state, in one of
// the forms landingWords writes, said in the language asked for. It is kept in
// English because it travels to the next centre with the handoff.
func landingSaid(english string) contract.Words {
	switch {
	case strings.HasPrefix(english, "landing "):
		return line("landing_direction", "direction", spokenCompass(strings.TrimPrefix(english, "landing ")))
	case strings.HasPrefix(english, "expect runway "):
		return line("expect_runway", "runway", spokenRunway(runwayOf(strings.TrimPrefix(english, "expect runway "))))
	case strings.HasPrefix(english, "runway ") && strings.HasSuffix(english, " transition"):
		said := strings.TrimSuffix(strings.TrimPrefix(english, "runway "), " transition")
		return line("runway_transition", "runway", spokenRunway(runwayOf(said)))
	}
	return literal(english)
}

// runwayOf is a runway said in English read back into its designator: "two
// six left" is 26L.
func runwayOf(spoken string) string {
	digitsOf := map[string]string{"zero": "0", "one": "1", "two": "2", "three": "3", "four": "4",
		"five": "5", "six": "6", "seven": "7", "eight": "8", "niner": "9", "nine": "9"}
	sides := map[string]string{"left": "L", "right": "R", "center": "C"}
	var out strings.Builder
	for word := range strings.FieldsSeq(spoken) {
		if digit, found := digitsOf[word]; found {
			out.WriteString(digit)
		} else if side, found := sides[word]; found {
			out.WriteString(side)
		}
	}
	return out.String()
}

// landingWords says which runway transition of an arrival the aircraft is to
// fly, or nothing where saying so would change nothing.
//
// A STAR with runway transitions publishes different altitudes off each one, so
// "descend via" alone does not say which restrictions were cleared. The
// controller says which: "descend via the CANUC seven arrival, landing west"
// (FAA JO 7110.65 4-5-7). The landing direction is used where it names the
// transition uniquely; where two runways that way fly different ones, the
// runway transition itself is named instead.
//
// That is FAA phraseology. NAV CANADA's RNAV phraseology names a STAR's
// transitions only by their enroute fix ("recleared KATIE two arrival, POLTY
// transition"), so at a Canadian field the runway is given as an expectation,
// "expect runway zero six left", whenever it is known.
func landingWords(field contract.Airport, procedure contract.Procedure, runway, transition string) string {
	runway = contract.NormalizeRunway(runway)
	if runway == "" {
		return ""
	}
	if field.Standard() == contract.StandardCanada {
		return "expect runway " + spokenRunway(runway).In(contract.LanguageEnglish)
	}
	flown := legsSignature(procedure.Path(runway, transition))
	direction := landingDirection(runway)
	distinct, sameWayDiffers := map[string]bool{}, false
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentRunway {
			continue
		}
		for _, end := range segment.Runways {
			signature := legsSignature(procedure.Path(end, transition))
			distinct[signature] = true
			if landingDirection(end) == direction && signature != flown {
				sameWayDiffers = true
			}
		}
	}
	if len(distinct) < 2 {
		// Every runway is flown the same way: nothing to choose between.
		return ""
	}
	if direction != "" && !sameWayDiffers {
		return "landing " + direction
	}
	return "runway " + spokenRunway(runway).In(contract.LanguageEnglish) + " transition"
}

// legsSignature is a path reduced to what a pilot flies: the fixes and the
// altitudes published at them.
func legsSignature(legs []contract.ProcedureLeg) string {
	var b strings.Builder
	for _, leg := range legs {
		b.WriteString(leg.Fix + "|" + leg.Path + "|" + leg.AltitudeRule + "|" +
			strconv.Itoa(leg.AltitudeFt) + ";")
	}
	return b.String()
}

// landingDirection is the compass point a runway lands toward: 08 east, 26
// west, 13 east, 15 south.
func landingDirection(runway string) string {
	digits := strings.TrimRight(runway, "LRC")
	number, err := strconv.Atoi(digits)
	if err != nil || number < 1 || number > 36 {
		return ""
	}
	heading := number * 10
	switch {
	case heading <= 45 || heading > 315:
		return "north"
	case heading <= 135:
		return "east"
	case heading <= 225:
		return "south"
	default:
		return "west"
	}
}

// spokenRunway is a runway as it is said: "two six left".
func spokenRunway(runway string) contract.Words {
	digitsOf := strings.TrimRight(runway, "LRC")
	side := ""
	switch strings.TrimPrefix(runway, digitsOf) {
	case "L":
		side = "runway_left"
	case "R":
		side = "runway_right"
	case "C":
		side = "runway_center"
	}
	if side == "" {
		return digits(digitsOf)
	}
	return joined(" ", digits(digitsOf), line(side))
}

// planArrival works out when this aircraft has to be cleared to descend via its
// filed arrival. found is false where there is nothing to plan to: no arrival,
// no published restriction the aircraft is above, or no way to place the fixes.
func (m *Module) planArrival(ctx context.Context, input contract.Input) (arrivalPlan, bool) {
	if m.fixes == nil {
		return arrivalPlan{}, false
	}
	procedure, field, filed := m.arrival(ctx, input)
	if !filed || len(procedure.Segments) == 0 {
		return arrivalPlan{}, false
	}
	transition := m.arrivalTransition(ctx, input, procedure)
	best, bottom, planned := 0.0, 0, false
	var bestLegs []contract.ProcedureLeg
	for _, runway := range m.arrivalRunways(ctx, input, field, procedure) {
		legs := procedure.Path(runway, transition)
		due, found := m.dueAlong(ctx, input.World.Ownship, legs)
		if !found {
			continue
		}
		// Where the runway is not known, the most demanding runway transition
		// plans the descent: starting early only costs level flight lower down,
		// while starting late misses a restriction.
		if !planned || due < best {
			best, bottom, planned, bestLegs = due, bottomOf(legs), true, legs
		}
	}
	if !planned {
		return arrivalPlan{}, false
	}
	plan := arrivalPlan{procedure: procedure, dueInNM: best, bottomFt: bottom, legs: bestLegs}
	if runway, known := m.runwayInUse(ctx, input, field); known {
		plan.runway = runway
		plan.landing = landingWords(field, procedure, runway, transition)
		if _, _, _, amended := m.assignedArrival(ctx, input); amended && plan.landing == "" {
			// Not the arrival filed: the pilot is told which way it goes.
			plan.landing = landingFor(field, runway).In(contract.LanguageEnglish)
		}
	}
	return plan, true
}

// arrivalTransition is the enroute transition the filed route joins the arrival
// by, or none.
func (m *Module) arrivalTransition(ctx context.Context, input contract.Input, procedure contract.Procedure) string {
	_, route, filed := m.filed(ctx, input)
	if !filed {
		return ""
	}
	named := routeNames(route)
	for _, transition := range procedure.Transitions {
		if named[strings.ToUpper(strings.TrimSpace(transition))] {
			return transition
		}
	}
	if routed, _, assigned := m.routedUnfiled(ctx, input); assigned &&
		strings.EqualFold(routed.procedure.Ident, procedure.Ident) {
		// An arrival the aircraft did not file is joined where this position
		// sent it.
		return routed.transition
	}
	return ""
}

// arrivalRunways is the runway the destination is landing on, or every runway
// the arrival serves when that is not known.
func (m *Module) arrivalRunways(ctx context.Context, input contract.Input, field contract.Airport, procedure contract.Procedure) []string {
	if runway, known := m.runwayInUse(ctx, input, field); known {
		return []string{runway}
	}
	var runways []string
	for _, segment := range procedure.Segments {
		if segment.Kind == contract.SegmentRunway {
			runways = append(runways, segment.Runways...)
		}
	}
	if len(runways) == 0 {
		return []string{""}
	}
	return runways
}

// runwayInUse is the destination's landing runway, where it is known.
func (m *Module) runwayInUse(ctx context.Context, input contract.Input, field contract.Airport) (string, bool) {
	if m.field == nil {
		return "", false
	}
	inUse, known, err := m.field.InUse(ctx, field.ICAO, contract.FiledQuery(ctx, m.plans, input.Flight.ID, field.ICAO, contract.ArrivalQuery(input)))
	if err != nil || !known || inUse.Runway == "" {
		return "", false
	}
	return inUse.Runway, true
}

// dueAlong is how many miles this aircraft can fly along an arrival's path
// before it has to start down to meet everything published on it.
func (m *Module) dueAlong(ctx context.Context, ownship contract.AircraftState, legs []contract.ProcedureLeg) (float64, bool) {
	leadNM := ownship.GroundspeedKts * descentLead.Hours()
	points, whole := m.placeLegs(ctx, ownship, legs)
	if !whole {
		// A fix that cannot be placed leaves every mile after it unknown.
		return 0, false
	}

	latitude, longitude := ownship.LatitudeDeg, ownship.LongitudeDeg
	trackNM := 0.0
	due, found := 0.0, false
	for _, point := range points[notYetPassed(ownship, points):] {
		from := geo.At(latitude, longitude)
		trackNM += from.DistanceNM(geo.At(point.latitude, point.longitude))
		latitude, longitude = point.latitude, point.longitude

		ceiling := restrictionCeiling(point.leg)
		if ceiling <= 0 || ownship.AltitudeFtMSL <= float64(ceiling) {
			continue
		}
		needNM := (ownship.AltitudeFtMSL-float64(ceiling))/1000*milesPerThousandFt + leadNM +
			decelerationNM(ownship, ceiling)
		if left := trackNM - needNM; !found || left < due {
			due, found = left, true
		}
	}
	return due, found
}

// placedLeg is an arrival leg with its fix found on the map.
type placedLeg struct {
	leg                 contract.ProcedureLeg
	latitude, longitude float64
}

// placeLegs finds the fixes of legs on the map, each searched for near the one
// before it, starting from the aircraft. It stops at the first vectored leg,
// and at the first fix it cannot place, when whole is false: the legs placed
// up to there are returned.
func (m *Module) placeLegs(ctx context.Context, ownship contract.AircraftState, legs []contract.ProcedureLeg) (points []placedLeg, whole bool) {
	latitude, longitude := ownship.LatitudeDeg, ownship.LongitudeDeg
	for _, leg := range legs {
		if leg.Vectored() {
			break
		}
		if leg.Fix == "" {
			continue
		}
		fix, placed, err := m.fixes.Fix(ctx, leg.Fix, latitude, longitude)
		if err != nil || !placed {
			return points, false
		}
		points = append(points, placedLeg{leg: leg, latitude: fix.LatitudeDeg, longitude: fix.LongitudeDeg})
		latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
	}
	return points, true
}

// notYetPassed is the index of the first fix of the arrival the aircraft has
// still to fly to, or len(points) where it is past them all.
//
// The aircraft is on the leg it is nearest, and the next fix is the end of that
// leg; before the first leg, it is the first fix. Counting from the arrival's
// first fix regardless would count miles back to a point behind the aircraft.
func notYetPassed(ownship contract.AircraftState, points []placedLeg) int {
	if len(points) < 2 {
		return 0
	}
	best, bestNM, before, beyond := 0, math.Inf(1), false, false
	for i := 0; i+1 < len(points); i++ {
		from, to := points[i], points[i+1]
		meanLatitude := (from.latitude + to.latitude) / 2 * math.Pi / 180
		toEast := (to.longitude - from.longitude) * 60 * math.Cos(meanLatitude)
		toNorth := (to.latitude - from.latitude) * 60
		atEast := (ownship.LongitudeDeg - from.longitude) * 60 * math.Cos(meanLatitude)
		atNorth := (ownship.LatitudeDeg - from.latitude) * 60
		lengthSquared := toEast*toEast + toNorth*toNorth
		along := 0.0
		if lengthSquared > 0 {
			along = (atEast*toEast + atNorth*toNorth) / lengthSquared
		}
		clamped := math.Max(0, math.Min(1, along))
		off := math.Hypot(atEast-clamped*toEast, atNorth-clamped*toNorth)
		if off < bestNM {
			best, bestNM, before, beyond = i, off, along < 0, along > 1
		}
	}
	if best == 0 && before {
		return 0
	}
	if best == len(points)-2 && beyond {
		// Past the last point: nothing on this route is ahead.
		return len(points)
	}
	return best + 1
}

// speedLimitAltitudeFt and speedLimitKts are the speed limit below ten
// thousand feet (14 CFR 91.117(a); CARs 602.32 in Canada).
const (
	speedLimitAltitudeFt = 10000
	speedLimitKts        = 250
)

// decelerationNM is the level flight a descent through ten thousand feet needs
// to slow to the speed limit before it can carry on down: a mile for every ten
// knots, from the airspeed the aircraft is actually flying. Nothing where the
// restriction is above ten thousand, the aircraft is already below it, or the
// simulator has not said how fast it is going.
func decelerationNM(ownship contract.AircraftState, ceilingFt int) float64 {
	if ceilingFt >= speedLimitAltitudeFt || ownship.AltitudeFtMSL <= speedLimitAltitudeFt {
		return 0
	}
	return max(ownship.IndicatedAirspeedKts-speedLimitKts, 0) / 10
}

// bottomOf is the lowest altitude an arrival's path publishes, at any rule:
// where a pilot descending via it ends up.
func bottomOf(legs []contract.ProcedureLeg) int {
	bottom := 0
	for _, leg := range legs {
		if leg.Vectored() {
			break
		}
		if leg.AltitudeFt > 0 && (bottom == 0 || leg.AltitudeFt < bottom) {
			bottom = leg.AltitudeFt
		}
	}
	return bottom
}

// restrictionCeiling is the altitude a leg says the aircraft may not be above
// there: an "at", an "at or below", or the top of a "between". Zero for a floor,
// which a descent does not have to make.
func restrictionCeiling(leg contract.ProcedureLeg) int {
	switch leg.AltitudeRule {
	case "@", "-", "B":
		return leg.AltitudeFt
	}
	return 0
}

// descendVia clears the aircraft for its arrival and the altitudes published on
// it, at the point it has to start down to meet them.
//
// An arrival suspended by an assigned altitude is cleared again as soon as the
// published descent is separated from every other aircraft, whether or not the
// plan says it is due: the aircraft was already on its way down.
func (m *Module) descendVia(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.DescendVia || state.ViaCancelled || state.handedOnBy(input.Station.ID) {
		// Off the arrival for weather, it comes back when the pilot asks to
		// rejoin it, not when the plan says the descent is due.
		return contract.Outcome{}, false, nil
	}
	if _, _, assigned := m.routedUnfiled(ctx, input); assigned && state.Arrival == "" {
		// An arrival the aircraft did not file is given as a route first
		// (clearArrival): "descend via" would clear it onto a track it is not
		// flying.
		return contract.Outcome{}, false, nil
	}
	plan, planned := m.planArrival(ctx, input)
	if !planned || (plan.dueInNM > 0 && !state.ViaSuspended) {
		return contract.Outcome{}, false, nil
	}
	if _, lost := m.conflict(ctx, input, plan.bottomFt); lost || m.viaOverGround(ctx, state, input) {
		// Saying "descend via" gives every altitude the arrival publishes, and
		// every level given has to be separated (5-5-4, 4-5-1). Where the
		// published descent is not, the aircraft is stepped down to the lowest
		// level that is, and the arrival is given when it can be (4-5-7). The
		// same applies where the aircraft is still on a direct or a heading to
		// the arrival, over ground higher than the altitudes it would start
		// down to (terrain.go).
		return m.stepDown(ctx, rec, state, input, plan)
	}
	words := descendViaWords(input.Flight.Callsign, plan.procedure.Ident, plan.landing)
	rec.Add(eventArrivalCleared, arrivalCleared{
		Procedure: plan.procedure.Ident, DescendVia: true, BottomFt: plan.bottomFt,
		Landing: plan.landing, Runway: plan.runway,
		ID: input.TransmissionID(), Phrase: contract.PhraseOf(words), At: input.Since(),
		Resumes:    state.ViaSuspended,
		Supersedes: state.Assigned != nil,
	})
	timers := []contract.TimerChange{readbacks.Arm(input.TransmissionID(), input.Since())}
	if state.Assigned != nil {
		// "Descend via" replaces the level that stood before it, so the
		// reminder for that level is cancelled. Left running, its readback and
		// this one would each be checked against the other.
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	outcome, err := rec.instruct(input, contract.CategoryClearance, words, descendViaElements(plan.procedure.Ident, plan.saidRunway()), timers...)
	return outcome, true, err
}

// stepDown descends an arrival whose published descent is not separated from
// the traffic, or not clear of the ground yet, as far as it is, with a plain
// "descend and maintain", and holds the arrival until descendVia can give it
// (FAA JO 7110.65 4-5-7). It does nothing where no lower level is separated, or
// the level standing is already as low.
func (m *Module) stepDown(ctx context.Context, rec *recorder, state State, input contract.Input, plan arrivalPlan) (contract.Outcome, bool, error) {
	if len(state.AlertedTracks) > 0 {
		// A safety alert's level stands until the encounter is over (2-1-6).
		return contract.Outcome{}, false, nil
	}
	level, held := m.clearLevel(ctx, state, input, plan.bottomFt)
	if level == 0 || float64(level) > input.World.Ownship.AltitudeFtMSL-1000 {
		return contract.Outcome{}, false, nil
	}
	if standing := state.Assigned; standing != nil && (standing.AltitudeFt <= level ||
		(held == heldByTerrain && state.ViaSuspended && standing.AltitudeFt-level < anotherStepFt)) {
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: level, At: input.Since(),
		Phrase: contract.PhraseOf(altitudeWords(input.Flight.Callsign, level, false, input.Station.Standard())),
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment, HoldsArrival: true})
	timers := []contract.TimerChange{readbacks.Arm(assignment.ID, input.Since())}
	if state.Assigned != nil {
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input), timers...)
	return outcome, true, err
}
