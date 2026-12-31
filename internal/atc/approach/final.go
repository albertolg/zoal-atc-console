package approach

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The final approach course, and an arrival's place relative to it.
//
// Vectoring to final needs three published facts:
//   - where the runway is, from the airport diagram;
//   - which way its course runs on a compass, from the approach procedure's
//     final segment. A heading a controller says is magnetic and the diagram's
//     geometry is true. The difference between the two is the field's variation
//     where the approach runs down the runway; where it does not, the field's
//     own variation is used (published_final.go);
//   - the altitude to intercept at, from the same final segment.

const (
	// interceptMinNM and interceptMaxNM are where an aircraft can be turned
	// onto final: far enough outside the threshold to join it before the final
	// approach fix (FAA JO 7110.65 5-9-1), near enough that the turn is onto
	// this runway's final and not onto a line forty miles long.
	interceptMinNM = 6
	interceptMaxNM = 25
	// interceptLateralNM is how far either side of the centreline an aircraft
	// can be and still be given its intercept heading.
	interceptLateralNM = 8
	// interceptAngleDeg is the angle a vector joins final at: thirty degrees,
	// the most 5-9-2 allows outside the approach gate.
	interceptAngleDeg = 30
	// gateNM is the least distance out on final a downwind is flown before
	// the turn in; further where the approach cannot be joined that close
	// (gate).
	gateNM = 12
	// downwindOffsetNM is how far beside the final course the downwind runs.
	downwindOffsetNM = 4
	// widestDownwindNM is the furthest beside final a downwind is flown for
	// the room to turn in the wind, and offsetSpareNM what is allowed on top
	// of that room for a downwind a little inside its line.
	widestDownwindNM = 6
	offsetSpareNM    = 0.3
	// establishedNM and establishedDeg are an aircraft on final: within a mile
	// of the centreline and pointing along it.
	establishedNM  = 1.0
	establishedDeg = 30
)

// final is one runway's final approach course.
type final struct {
	runway       string
	thresholdLat float64
	thresholdLon float64
	// unitEast and unitNorth are the landing direction.
	unitEast, unitNorth float64
	trueCourse          float64
	// variation is true minus magnetic: variationFor.
	variation   float64
	interceptFt int
	// parallelFt is how much higher than that final is joined, to keep clear of
	// arrivals turning on to a parallel (riseFor).
	parallelFt int
	// parallelAbove is a parallel landed on too whose final is joined higher than
	// this one.
	parallelAbove bool
	// joinGroundFt is the lowest altitude over the ground where final is
	// joined, and walledIn a final no altitude inside the window joins clear of
	// it (overJoin).
	joinGroundFt int
	walledIn     bool
	// measured is a field in mountains, where the ground along the way is the
	// floor and not the sector altitude where the aircraft is (belowSectors).
	measured bool
	// fixFt is the altitude the procedure publishes at its final approach fix,
	// where it marks one; the approach gate is measured from there. Zero where
	// it marks none, and interceptFt stands in.
	fixFt int
	// steep is the descent the procedure publishes where that is steeper than
	// three degrees (steep_final.go); the zero value is three degrees.
	steep     steepDescent
	procedure contract.Procedure
	// field is the airport, for its published sector altitudes.
	field contract.Airport
}

// finalFor is the final approach course for a published approach to a runway,
// or nothing where the field's diagram does not draw that runway end.
//
// Nothing, too, for an approach whose final turns: there is no one course to
// draw, and it is joined where it is published to begin (curved.go).
func (m *Module) finalFor(ctx context.Context, input contract.Input, runway string, procedure contract.Procedure) (final, bool) {
	if m.surfaces == nil || curvedFinal(procedure) {
		return final{}, false
	}
	surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility)
	if err != nil || !found {
		return final{}, false
	}
	wanted := contract.NormalizeRunway(runway)
	for _, pavement := range surface.Runways {
		if len(pavement.Ends) != 2 {
			continue
		}
		for i, end := range pavement.Ends {
			if contract.NormalizeRunway(end.Ident) != wanted {
				continue
			}
			far := pavement.Ends[1-i]
			endPosition := end.Position()
			east, north := endPosition.OffsetMeters(far.Position())
			length := math.Hypot(east, north)
			if length == 0 {
				return final{}, false
			}
			f := final{
				runway: wanted, thresholdLat: end.LatitudeDeg, thresholdLon: end.LongitudeDeg,
				unitEast: east / length, unitNorth: north / length, procedure: procedure,
			}
			f.trueCourse = math.Mod(math.Atan2(f.unitEast, f.unitNorth)*180/math.Pi+360, 360)
			course, altitude := publishedFinal(procedure)
			f.interceptFt = altitude
			f.fixFt = finalFixAltitude(procedure)
			if field, issue := m.field(ctx, input); issue == "" {
				f.field = field
			}
			f.measured = m.belowSectors(ctx, input)
			f.variation = variationFor(f.trueCourse, course, f.field)
			if flownOnLocalizer(procedure) {
				if localizer, published := f.field.LocalizerFor(wanted); published {
					f = f.alongLocalizer(localizer)
				}
			} else {
				f = m.alongPublished(ctx, f)
			}
			f.steep = m.steepDescentOf(ctx, f)
			f.parallelFt, f.parallelAbove = m.riseFor(ctx, input, surface, f)
			return m.overJoin(ctx, input, f), true
		}
	}
	return final{}, false
}

// publishedFinal is a procedure's final approach course and the altitude it is
// joined at: the magnetic course of the first leg on the final segment that
// publishes one, and the first altitude published there.
func publishedFinal(procedure contract.Procedure) (int, int) {
	course, altitude := 0, 0
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if course == 0 && leg.CourseDeg > 0 && leg.Path != "VA" && leg.Path != "VM" {
				course = leg.CourseDeg
			}
			if altitude == 0 && leg.AltitudeFt > 0 {
				altitude = leg.AltitudeFt
			}
		}
	}
	return course, altitude
}

// finalFixAltitude is the altitude published at the final approach fix of a
// procedure's final segment, or zero where no leg is marked as the fix.
//
// The first altitude on the final segment is where it is joined, which may be
// an intermediate fix higher than the final approach fix. The approach gate is
// measured from the final approach fix (FAA JO 7110.65 5-9-1), so measuring
// from the first altitude would put it too far out.
func finalFixAltitude(procedure contract.Procedure) int {
	for _, segment := range procedure.Segments {
		if segment.Kind != contract.SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Role == contract.FixFinalApproach && !leg.Missed && leg.AltitudeFt > 0 {
				return leg.AltitudeFt
			}
		}
	}
	return 0
}

// gateFixFt is the altitude the approach gate is measured from: the final
// approach fix's where the procedure marks one, otherwise the altitude final
// is joined at.
func (f *final) gateFixFt() int {
	if f.fixFt > 0 {
		return f.fixFt
	}
	return f.interceptFt
}

// position is where a point is relative to final: how many miles out along the
// extended centreline, and how far beside it, positive to the left of an
// aircraft flying the final course.
func (f *final) position(latitude, longitude float64) (outboundNM, leftNM float64) {
	point := geo.At(f.thresholdLat, f.thresholdLon)
	east, north := point.OffsetMeters(geo.At(latitude, longitude))
	along := east*f.unitEast + north*f.unitNorth
	left := f.unitEast*north - f.unitNorth*east
	return -along / metersPerNauticalMile, left / metersPerNauticalMile
}

// magnetic is a true bearing said as a magnetic heading, in whole degrees, 1
// to 360.
func (f *final) magnetic(trueDeg float64) int {
	heading := int(math.Round(math.Mod(trueDeg-f.variation+720, 360)))
	if heading <= 0 {
		heading += 360
	}
	return heading
}

// Headings are assigned in five-degree steps: "turn right heading two five
// five", never "two five three".

// assignedHeading is a true heading as the magnetic heading a controller
// assigns: the nearest five degrees, 360 rather than 000.
func (f *final) assignedHeading(trueDeg float64) int {
	return fiveDegrees(float64(f.magnetic(trueDeg)))
}

// interceptHeadingAssigned is the intercept heading in five-degree steps,
// rounded toward the final course rather than to the nearest five. The
// intercept is already the thirty degrees FAA JO 7110.65 5-9-2 allows at most,
// so rounding away from the course would turn 053 onto an 083 final into 050,
// a thirty-three degree intercept; toward it, 055.
func (f *final) interceptHeadingAssigned(trueDeg float64) int {
	heading := float64(f.magnetic(trueDeg))
	course := float64(f.magnetic(f.trueCourse))
	toward := math.Mod(course-heading+540, 360) - 180
	switch {
	case toward > 0:
		return fiveDegrees(math.Ceil(heading/5) * 5)
	case toward < 0:
		return fiveDegrees(math.Floor(heading/5) * 5)
	}
	return fiveDegrees(heading)
}

func fiveDegrees(heading float64) int {
	rounded := int(math.Round(math.Mod(heading+360, 360)/5)) * 5
	if rounded <= 0 {
		rounded += 360
	}
	if rounded > 360 {
		rounded -= 360
	}
	return rounded
}

// positioned reports an aircraft that can be turned straight onto final: in the
// window beside it, and pointed at it or across it rather than away. One flying
// away would roll out of the turn on the far side of the course.
func (f *final) positioned(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return outbound >= interceptMinNM && outbound <= interceptMaxNM && math.Abs(left) <= interceptLateralNM &&
		f.converging(ownship)
}

// convergingDeg is how far off the final course an aircraft's heading can be
// and still be joining it: up to a base leg at ninety degrees and a little
// past, never flying away.
const convergingDeg = 120

func (f *final) converging(ownship contract.AircraftState) bool {
	return math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) <= convergingDeg
}

// baseHeading is the true heading of a base leg: one that makes good a track
// square to final, toward the centreline from the side the aircraft is on.
func (f *final) baseHeading(ownship contract.AircraftState) float64 {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if left >= 0 {
		return makingGood(ownship, f.trueCourse+90)
	}
	return makingGood(ownship, f.trueCourse+270)
}

// windowHeading is the true heading toward the last point a base is given
// from, on the centreline lastBaseNM out, with the drift the radar shows taken
// off: the way back into the window final is joined in, for an aircraft
// beyond it.
func (f *final) windowHeading(ownship contract.AircraftState) float64 {
	pointEast := -f.unitEast * lastBaseNM * metersPerNauticalMile
	pointNorth := -f.unitNorth * lastBaseNM * metersPerNauticalMile
	point := geo.At(f.thresholdLat, f.thresholdLon)
	east, north := point.OffsetMeters(ownship.Position())
	bearing := math.Atan2(pointEast-east, pointNorth-north) * 180 / math.Pi
	return makingGood(ownship, bearing)
}

// interceptHeading is the true heading that joins final from where the aircraft
// is: the final course turned thirty degrees toward the centreline, or the
// course itself when the aircraft is already on it.
func (f *final) interceptHeading(ownship contract.AircraftState) float64 {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	switch {
	case math.Abs(left) < 0.3:
		return f.trueCourse
	case left > 0:
		// Left of final: the centreline is to the right.
		return math.Mod(f.trueCourse+interceptAngleDeg, 360)
	default:
		return math.Mod(f.trueCourse-interceptAngleDeg+360, 360)
	}
}

// Where final is joined.
//
// The final approach course is joined at least two miles outside the approach
// gate, which is a mile outside the final approach fix (FAA JO 7110.65 5-9-1),
// and at an altitude that meets the glideslope from below, so no closer than
// where the glidepath climbs through the altitude the aircraft is held at. The
// final approach fix is taken to be where its altitude (gateFixFt) meets the
// glidepath, which is where an ILS puts it.

// joinNM is how far from the threshold an aircraft turned onto final now meets
// the course, at the intercept angle from where it is.
func (f *final) joinNM(ownship contract.AircraftState) float64 {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return joinFrom(outbound, left)
}

// joinFrom is where the intercept from a point beside final meets it.
func joinFrom(outbound, left float64) float64 {
	if math.Abs(left) < 0.3 {
		return outbound
	}
	return outbound - math.Abs(left)/math.Tan(interceptAngleDeg*math.Pi/180)
}

// The turn takes room.
//
// The turn in is judged from where the aircraft will be once it has heard it
// and rolled out, not from where it is. The instruction and the pilot's
// response are a straight leg. The turn is a 25-degree-bank arc at its
// airspeed, carried by the wind, onto the intercept heading. A fast aircraft
// turning through a large angle moves miles in that time, enough to fly through
// the localizer.

const (
	// turnLeadSeconds is how long an aircraft flies on before it starts to
	// turn: the instruction said, the pilot's response, and the next position
	// report this position sees.
	turnLeadSeconds = 12.0
	// turnBankDeg is the bank an airliner turns at on vectors.
	turnBankDeg = 25.0
	// slowestVectoredKts is the groundspeed assumed for an aircraft that
	// reports none.
	slowestVectoredKts = 180.0
)

// The wind.
//
// A wind across final carries an aircraft sideways, so headings are given with
// the drift taken off. Where the radar has a track, the projections carry the
// aircraft along it, and the turns they fly drift the same way. Where it has
// none, they carry it along its heading.

// through is how far an aircraft goes a second through the air, and how far the
// wind carries it, outbound along final and to the left of it, in miles.
func (f *final) through(ownship contract.AircraftState) (nmPerSecond, outboundNM, leftNM float64) {
	speed, east, north := air(ownship)
	east, north = east/3600, north/3600
	return speed / 3600, -(east*f.unitEast + north*f.unitNorth), f.unitEast*north - f.unitNorth*east
}

// turnPath is an aircraft flown forward relative to final a second at a time:
// where it is, which way it points against the course, and how fast it turns
// at turnBankDeg of bank at its speed through the air.
type turnPath struct {
	outboundNM, leftNM float64
	// relative is its heading against the final course, in radians: positive
	// is turned left of it.
	relative                         float64
	nmPerSecond, driftOut, driftLeft float64
	// rate is how far it turns in a second, in radians.
	rate float64
}

// turnFrom starts a turnPath where an aircraft now is, on its heading.
func (f *final) turnFrom(ownship contract.AircraftState) *turnPath {
	path := &turnPath{relative: angleBetween(ownship.HeadingDeg, f.trueCourse) * math.Pi / 180}
	path.outboundNM, path.leftNM = f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	path.nmPerSecond, path.driftOut, path.driftLeft = f.through(ownship)
	metresPerSecond := path.nmPerSecond * metersPerNauticalMile
	path.rate = 9.80665 * math.Tan(turnBankDeg*math.Pi/180) / metresPerSecond
	return path
}

// step flies the aircraft straight on for seconds, the wind carrying it too.
func (p *turnPath) step(seconds float64) {
	p.outboundNM += (p.driftOut - p.nmPerSecond*math.Cos(p.relative)) * seconds
	p.leftNM += (p.driftLeft - p.nmPerSecond*math.Sin(p.relative)) * seconds
}

// towardSide is the way a turn toward the centreline goes from where the
// aircraft is: right of final the centreline is to the right, a turn that
// raises the heading relative to the course; left of it, one that lowers it.
func (p *turnPath) towardSide() float64 {
	if p.leftNM > 0 {
		return -1
	}
	return 1
}

// remaining is how far the aircraft has to turn, in direction, to point at
// target relative to the course.
func (p *turnPath) remaining(direction, target float64) float64 {
	return math.Mod(direction*(target-p.relative)+4*math.Pi, 2*math.Pi)
}

// turnInDirection flies the turn onto target in direction, however far round
// that is, and rolls out on it.
func (p *turnPath) turnInDirection(direction, target float64) {
	for remaining := p.remaining(direction, target); remaining > p.rate; remaining -= p.rate {
		p.relative += direction * p.rate
		p.step(1)
	}
	p.relative = target
	p.step(1)
}

// waitingOvershoots reports an aircraft still turning onto the base it was
// given that would be carried within baseMarginNM of final, or through it, if
// the intercept waited for it to roll out. It flies the rest of the base turn
// until the aircraft is within onHeadingDeg of the base heading, then the time
// it takes to hear the intercept, then the turn onto it, all toward the
// centreline at twenty-five degrees of bank.
func (f *final) waitingOvershoots(ownship contract.AircraftState, baseTrueDeg float64) bool {
	path := f.turnFrom(ownship)
	if math.Abs(path.leftNM) < 0.3 {
		return false
	}
	direction := path.towardSide()
	side := path.leftNM
	turnTo := func(target float64) bool {
		if path.remaining(direction, target) > 1.2*math.Pi {
			// Not a turn the aircraft is making toward the centreline.
			return false
		}
		path.turnInDirection(direction, target)
		return true
	}
	base := angleBetween(baseTrueDeg, f.trueCourse) * math.Pi / 180
	if !turnTo(base - direction*onHeadingDeg*math.Pi/180) {
		return false
	}
	path.step(turnLeadSeconds)
	intercept := angleBetween(f.interceptHeading(ownship), f.trueCourse) * math.Pi / 180
	if !turnTo(intercept) {
		return false
	}
	return math.Signbit(path.leftNM) != math.Signbit(side) || math.Abs(path.leftNM) < baseMarginNM
}

// rolledOut is where an aircraft given the intercept now is, relative to final,
// once it is on the intercept heading.
func (f *final) rolledOut(ownship contract.AircraftState) (outboundNM, leftNM float64) {
	return f.turnedTo(ownship, f.interceptHeading(ownship))
}

// turnedTo is where an aircraft given a true heading now is, relative to
// final, once it has turned the short way onto it.
func (f *final) turnedTo(ownship contract.AircraftState, trueHeading float64) (outboundNM, leftNM float64) {
	path := f.turnFrom(ownship)
	target := angleBetween(trueHeading, f.trueCourse) * math.Pi / 180
	path.step(turnLeadSeconds)
	for elapsed := 0.0; elapsed < 600; elapsed++ {
		remaining := math.Mod(target-path.relative+3*math.Pi, 2*math.Pi) - math.Pi
		if math.Abs(remaining) <= path.rate {
			path.relative = target
			path.step(1)
			break
		}
		path.relative += math.Copysign(path.rate, remaining)
		path.step(1)
	}
	return path.outboundNM, path.leftNM
}

// The base takes room too.
//
// A turn from a downwind onto a thirty-degree intercept is a hundred and fifty
// degrees of heading, and at 250 knots and twenty-five degrees of bank it moves
// the aircraft three and a half miles across. A base is given only where that
// turn, flown in one piece from where the aircraft is, still leaves it short of
// final; inside that, the downwind is widened first.

// baseMarginNM is how far short of final the tightest turn from the downwind
// onto the intercept must leave an aircraft for its base to be given: the
// reports between the base and the turn in, and a pilot slow to roll out.
const baseMarginNM = 0.5

// roomForBase reports an aircraft far enough beside final to be turned onto a
// base from where it is: one continuous turn toward the centreline onto the
// intercept heading, after the time it takes to hear it, leaves it short of
// final by baseMarginNM.
func (f *final) roomForBase(ownship contract.AircraftState) bool {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(left) < 0.3 {
		return false
	}
	_, after := f.turnedToward(ownship, f.interceptHeading(ownship))
	return math.Signbit(after) == math.Signbit(left) && math.Abs(after) >= baseMarginNM
}

// turnsOutBeside reports an aircraft that can be turned back out from its base and stay on
// its own side of final. The way round is through the outbound course, and at 245 knots it
// takes three miles toward final first.
func (f *final) turnsOutBeside(ownship contract.AircraftState) bool {
	path := f.turnFrom(ownship)
	side, nearest := math.Copysign(1, path.leftNM), math.Abs(path.leftNM)
	target := angleBetween(f.extendHeading(ownship), f.trueCourse) * math.Pi / 180
	path.step(turnLeadSeconds)
	for elapsed := 0.0; elapsed < 600; elapsed++ {
		nearest = min(nearest, side*path.leftNM)
		remaining := math.Mod(target-path.relative+3*math.Pi, 2*math.Pi) - math.Pi
		if math.Abs(remaining) <= path.rate {
			break
		}
		path.relative += math.Copysign(path.rate, remaining)
		path.step(1)
	}
	return nearest >= baseMarginNM
}

// tooFastToTurn reports a groundspeed at which the turn from a downwind onto
// the intercept, at twenty-five degrees of bank, moves an aircraft further
// across than the downwind is flown beside final leaves room for.
func tooFastToTurn(groundspeedKts float64) bool {
	metresPerSecond := groundspeedKts * metersPerNauticalMile / 3600
	radiusNM := metresPerSecond * metresPerSecond / (9.80665 * math.Tan(turnBankDeg*math.Pi/180)) / metersPerNauticalMile
	across := radiusNM * (1 + math.Cos(interceptAngleDeg*math.Pi/180))
	return across+baseMarginNM > downwindOffsetNM
}

// turnedToward is where an aircraft turning toward the centreline onto a true
// heading is, relative to final, once it has rolled out: a straight leg while
// the instruction is said and answered, then a 25-degree-bank arc at its
// groundspeed. Unlike rolledOut it always turns toward final, however far
// round that is, as a base from a downwind does.
func (f *final) turnedToward(ownship contract.AircraftState, trueHeading float64) (outboundNM, leftNM float64) {
	path := f.turnFrom(ownship)
	target := angleBetween(trueHeading, f.trueCourse) * math.Pi / 180
	// The way round is decided where the instruction is given, before the
	// straight leg while it is said and answered.
	direction := path.towardSide()
	path.step(turnLeadSeconds)
	path.turnInDirection(direction, target)
	return path.outboundNM, path.leftNM
}

// On the way to the downwind.
//
// An aircraft sent toward the far end of a downwind can close the downwind line
// at an angle that converging counts as joining final. It must not be taken for
// one on its base, too high to turn in, and orbited.

// headingForDownwind reports an aircraft on vectors that has not been given
// its base, still short of where its downwind turns in and flying away from
// the field along final, more than outboundDeg off its course: on its way to
// its downwind, whatever angle it closes the downwind line at.
func (f *final) headingForDownwind(ownship contract.AircraftState, vectoring Vectoring) bool {
	if vectoring.Base {
		return false
	}
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(left) <= establishedNM || outbound >= f.gate(ownship)-1 {
		return false
	}
	return math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) > outboundDeg
}

// outboundDeg is how far off the final course a heading has to be to be
// flying away from the field rather than square to final: a base with the
// wind taken off is a few degrees either side of ninety.
const outboundDeg = 105

// throughFinal reports an aircraft that, turned onto the intercept now, would
// already be on final or across it by the time it rolled out: waiting can only
// carry it further through.
func (f *final) throughFinal(ownship contract.AircraftState) bool {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	_, after := f.rolledOut(ownship)
	return math.Abs(after) < 0.3 || math.Signbit(after) != math.Signbit(left)
}

// joinsInTimeOnceTurned reports a turn onto final now meeting the course where
// it may be joined, from where the aircraft rolls out.
func (f *final) joinsInTimeOnceTurned(ownship contract.AircraftState) bool {
	outbound, left := f.rolledOut(ownship)
	return joinFrom(outbound, left) >= f.earliestJoinNM(ownship)
}

// earliestJoinNM is the closest to the threshold final may be joined.
func (f *final) earliestJoinNM(ownship contract.AircraftState) float64 {
	return f.earliestJoinAt(f.joinAltitude(ownship))
}

// earliestJoinAt is earliestJoinNM for an aircraft held at an altitude until it
// is established.
func (f *final) earliestJoinAt(altitudeFt int) float64 {
	gate := 0.0
	if fix := f.gateFixFt(); fix > 0 {
		gate = f.glidepathNM(float64(fix)) + approachGateNM
	}
	below := f.glidepathNM(float64(altitudeFt))
	return math.Max(gate+joinOutsideGateNM, below)
}

const (
	// approachGateNM is the approach gate's distance outside the final
	// approach fix, and joinOutsideGateNM how far outside the gate final is
	// joined (FAA JO 7110.65 5-9-1).
	approachGateNM    = 1.0
	joinOutsideGateNM = 2.0
	// joinLateralNM is how far beside final a downwind is turned in at: the
	// distance the thirty-degree intercept closes the centreline from.
	joinLateralNM = 2.0
)

// latestJoinNM is the closest to the threshold final may be joined at all:
// the final approach fix, or further out where the aircraft is joining from
// below a glidepath that crosses its altitude further out. FAA JO 7110.65
// 5-9-1 lets a controller turn an aircraft in inside the approach gate when
// the pilot asks, never inside the fix. An aircraft in an emergency that has
// asked for the runway has asked.
func (f *final) latestJoinNM(ownship contract.AircraftState) float64 {
	fix := 0.0
	if published := f.gateFixFt(); published > 0 {
		fix = f.glidepathNM(float64(published))
	}
	below := f.glidepathNM(float64(f.joinAltitude(ownship)))
	return math.Max(fix, below)
}

// joinsInTime reports a turn onto final now meeting the course where it may be
// joined.
func (f *final) joinsInTime(ownship contract.AircraftState) bool {
	return f.joinNM(ownship) >= f.earliestJoinNM(ownship)
}

// betterLater reports an aircraft whose join point moves out if the turn
// waits: one flying a base, more than the intercept angle off the final
// course, still short of the centreline and outside where final may be joined.
// One already converging at the intercept angle meets final at the same point
// whenever it turns, and one too close in cannot be helped by waiting.
func (f *final) betterLater(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(left) < 0.3 || outbound < f.earliestJoinNM(ownship) {
		return false
	}
	return math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) > interceptAngleDeg+15
}

// gate is how far out on final a downwind turns in: far enough that from
// joinLateralNM beside final the intercept joins it where it may be joined,
// never closer than gateNM, and further out where the aircraft needs the miles
// to come down in.
//
// It is placed where the height still to lose fits in the track miles to the
// join at a normal descent, which FAA JO 7110.65 4-8-1 puts at 150 to 300 feet
// a mile. Where no point inside the window gives enough, it is the one that
// gives the most, and an extension or a three-sixty loses the rest. As the
// aircraft comes down the point comes in with it, so a pilot who descends
// promptly is turned in sooner.
func (f *final) gate(ownship contract.AircraftState) float64 {
	least := f.leastGate(ownship)
	lose := ownship.AltitudeFtMSL - float64(f.joinAltitude(ownship))
	if f.joinAltitude(ownship) <= 0 || lose <= aboveGlidepathFt || least >= lastBaseNM {
		return least
	}
	best, bestMiles := least, 0.0
	for gate := least; gate <= lastBaseNM; gate++ {
		miles := f.trackMilesVia(ownship, gate)
		if lose <= miles*normalDescentFtPerNM {
			return gate
		}
		if miles > bestMiles {
			best, bestMiles = gate, miles
		}
	}
	return best
}

// leastGate is the closest a turn in may be: far enough that from joinLateralNM
// beside final the intercept joins it where it may be joined, and never closer
// than gateNM. It is the gate for an aircraft already converging on final,
// which a longer downwind cannot help: one too high there is extended.
func (f *final) leastGate(ownship contract.AircraftState) float64 {
	return math.Max(gateNM, f.earliestJoinNM(ownship)+joinLateralNM/math.Tan(interceptAngleDeg*math.Pi/180))
}

// normalDescentFtPerNM is the most a normal descent loses in a mile: the top of
// the 150 to 300 feet FAA JO 7110.65 4-8-1 says to expect.
const normalDescentFtPerNM = 300.0

// trackMilesVia is how far an aircraft flies to join final by way of a downwind
// turning in gateOut miles out: to the end of the downwind, along the base to
// joinLateralNM beside final, and down the intercept to the course.
func (f *final) trackMilesVia(ownship contract.AircraftState, gateOut float64) float64 {
	east, north := f.downwindEnd(ownship, gateOut)
	point := geo.At(f.thresholdLat, f.thresholdLon)
	ownEast, ownNorth := point.OffsetMeters(ownship.Position())
	toEnd := math.Hypot(east-ownEast, north-ownNorth) / metersPerNauticalMile
	return toEnd + (f.downwindOffset(ownship) - joinLateralNM) + joinLateralNM/math.Sin(interceptAngleDeg*math.Pi/180)
}

// downwindOffset is how far beside final this aircraft's downwind is flown:
// downwindOffsetNM, or wider, up to widestDownwindNM, where the turn from it
// onto the intercept needs more. A wind toward final can carry the aircraft a
// mile across in the minute that turn takes. The turn is flown at the speed it
// will be given for it, not the one the aircraft is still slowing from.
func (f *final) downwindOffset(ownship contract.AircraftState) float64 {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	turning := inWind(ownship, windOn(ownship))
	turning.IndicatedAirspeedKts = trueAirspeed(ownship)
	if tooFastToTurn(ownship.GroundspeedKts) {
		turning.IndicatedAirspeedKts = math.Min(turning.IndicatedAirspeedKts, downwindKts)
	}
	turning.AltitudeFtMSL = 0
	turning.HeadingDeg = makingGood(turning, f.trueCourse+180)
	_, after := f.turnedToward(turning, f.interceptHeading(turning))
	return math.Max(downwindOffsetNM, math.Min(math.Abs(left-after)+baseMarginNM+offsetSpareNM, widestDownwindNM))
}

// downwindEnd is the point a downwind turning in gateOut miles out is flown to,
// in metres east and north of the threshold: downwindOffset beside final on the
// aircraft's side.
func (f *final) downwindEnd(ownship contract.AircraftState, gateOut float64) (float64, float64) {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	side := f.downwindOffset(ownship)
	if left < 0 {
		side = -side
	}
	east := -f.unitEast*gateOut*metersPerNauticalMile - f.unitNorth*side*metersPerNauticalMile
	north := -f.unitNorth*gateOut*metersPerNauticalMile + f.unitEast*side*metersPerNauticalMile
	return east, north
}

// downwindHeading is the true heading that makes good a track to the point a
// downwind is flown to: gate out on final, downwindOffset beside it on the
// aircraft's side. It is aimed from where the aircraft will be once it has
// turned onto it, because a right-angle turn at 250 knots ends two miles from
// where it was given.
func (f *final) downwindHeading(ownship contract.AircraftState) float64 {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	gateOut, side := f.gate(ownship), f.downwindOffset(ownship)
	if left < 0 {
		side = -side
	}
	toward := func(outbound, left float64) float64 {
		return makingGood(ownship, f.trueCourse+math.Atan2(left-side, outbound-gateOut)*180/math.Pi)
	}
	heading := toward(outbound, left)
	if math.Abs(angleBetween(heading, ownship.HeadingDeg)) <= aimAgainDeg {
		return heading
	}
	for range 3 {
		outbound, left = f.turnedTo(ownship, heading)
		if math.Hypot(gateOut-outbound, side-left) < downwindOffsetNM {
			// The turn ends at the point itself: there is nothing to aim.
			return heading
		}
		heading = toward(outbound, left)
	}
	return heading
}

// downwindMiss is how far from the downwind line the aircraft arrives abeam the
// turn-in point, gateOut miles out, if it holds trueHeading and the wind keeps
// carrying it, counted double inside the line; flying is false for a heading
// that does not carry it out along the downwind at all, which no distance at
// the turn-in point describes.
func (f *final) downwindMiss(ownship contract.AircraftState, trueHeading, gateOut float64) (miss float64, flying bool) {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if math.Abs(angleBetween(trueHeading, ownship.HeadingDeg)) > aimAgainDeg {
		// Still to turn onto it, or turning.
		outbound, left = f.turnedTo(ownship, trueHeading)
	}
	relative := angleBetween(trueHeading, f.trueCourse) * math.Pi / 180
	// A second's flight: outbound grows by -cos, left by -sin (see
	// turnedTo), and each by the drift.
	nmPerSecond, driftOut, driftLeft := f.through(ownship)
	away := -math.Cos(relative)*nmPerSecond + driftOut
	if away < math.Cos((90-interceptAngleDeg)*math.Pi/180)*nmPerSecond {
		// Less than thirty degrees of its heading takes it away from the
		// field: not a downwind being flown.
		return 0, false
	}
	side := 1.0
	if left < 0 {
		side = -1
	}
	seconds := math.Max(gateOut-outbound, 0) / away
	arrives := left + (driftLeft-math.Sin(relative)*nmPerSecond)*seconds
	miss = side*arrives - f.downwindOffset(ownship)
	if miss < 0 {
		// Inside the line is where the room to turn runs out, so it counts
		// double.
		miss *= -2
	}
	return miss, true
}

// flownHeading is the true heading the aircraft is flying, or the one it was
// just given and is still turning to, so that a new heading is not judged
// against the one being left.
func flownHeading(state State, input contract.Input) float64 {
	ownship := input.World.Ownship
	assigned := state.Assigned
	if assigned == nil || assigned.HeadingDeg == 0 || assigned.Orbit || assigned.At.IsZero() {
		return ownship.HeadingDeg
	}
	if input.Since().Sub(assigned.At) < turningWindow {
		return assigned.HeadingTrueDeg
	}
	return ownship.HeadingDeg
}

// established reports an aircraft on final: inside the tower's distance, on the
// centreline and pointing along it.
func (f *final) established(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if outbound <= 0 || outbound > towerHandoffNM || math.Abs(left) > establishedNM {
		return false
	}
	return math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) <= establishedDeg
}

const (
	// visualJoinLateralNM is how far beside the final a visual arrival can be
	// and still be joining it: a base leg's width.
	visualJoinLateralNM = 3.0
	// visualHandoffAnywhereNM is near enough the field that a visual arrival
	// is Tower's however it is flying: inside the tower's own airspace.
	visualHandoffAnywhereNM = 4.0
)

// joining reports a visual arrival on its final or turning onto it: ahead of
// the threshold inside the tower's distance, within a base leg of the
// centreline, and established on it or heading in toward it rather than
// along, across or away from it.
func (f *final) joining(ownship contract.AircraftState) bool {
	if f.established(ownship) {
		return true
	}
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	if outbound <= 0 || outbound > towerHandoffNM || math.Abs(left) > visualJoinLateralNM {
		return false
	}
	// The aircraft's heading, resolved onto the direction to its left of the
	// final course: positive is moving further left.
	radians := ownship.HeadingDeg * math.Pi / 180
	leftward := math.Sin(radians)*-f.unitNorth + math.Cos(radians)*f.unitEast
	if left*leftward >= 0 {
		return false
	}
	// Turning in, not flying the final backwards.
	return math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) < 120
}

// angleBetween is a minus b, folded into -180..180.
func angleBetween(a, b float64) float64 {
	return math.Mod(a-b+540, 360) - 180
}

// turnWord is which way an aircraft is told to turn to a new heading: neither, "fly
// heading", for one it is already close to. The record of the instruction keeps it,
// so what is said and what is sent (elements.go) are the one value.
func turnWord(currentTrueDeg, newTrueDeg float64) contract.TurnDirection {
	difference := angleBetween(newTrueDeg, currentTrueDeg)
	switch {
	case math.Abs(difference) < 5:
		return contract.TurnEither
	case difference > 0:
		return contract.TurnRight
	default:
		return contract.TurnLeft
	}
}

// Nothing here is assigned below the published terrain floor.
//
// A radar controller vectors at or above the minimum vectoring altitude and
// clears an arrival to join its approach at an altitude that keeps it there
// until it is established on a published segment (FAA JO 7110.65 5-6-1, 5-9-1;
// NAV CANADA ATC MANOPS 549). This console has no minimum vectoring altitude
// chart, so it uses the field's minimum sector altitude as the conservative
// stand-in: a thousand feet over every obstacle within twenty-five miles, by
// sector.

// floorAt is the lowest altitude this position assigns over a point: the
// published sector altitude there, or where the point is outside every circle,
// the highest the field publishes. Zero where it publishes none, and at a field
// in mountains, where every level is raised for the ground along the way it is
// given for instead (lowestOver).
func (f *final) floorAt(latitude, longitude float64) int {
	if f.measured {
		return 0
	}
	return f.sectorAt(latitude, longitude)
}

// sectorAt is floorAt for an aircraft on a published route, in mountains too.
func (f *final) sectorAt(latitude, longitude float64) int {
	feet, _ := f.field.SafeAltitudeAt(latitude, longitude)
	return roundUpHundred(feet)
}

// joinAltitude is the altitude an aircraft here is brought down to and held at
// until established: the approach's own intercept altitude, raised where a
// parallel is landed on too, or the sector altitude or the ground where it is
// joined, where that is higher.
func (f *final) joinAltitude(ownship contract.AircraftState) int {
	return max(f.interceptFt+f.parallelFt, f.joinGroundFt, f.floorAt(ownship.LatitudeDeg, ownship.LongitudeDeg))
}

func roundUpHundred(feet int) int {
	if feet <= 0 {
		return 0
	}
	return (feet + 99) / 100 * 100
}

// An arrival is never turned onto final above the glidepath.
//
// The final approach course is intercepted at an altitude that lets the
// aircraft join the glideslope from below (FAA JO 7110.65 5-9-1). An aircraft
// too high for that is extended, away from the field on its own side of the
// final course, until it has come down, and is turned in then.

const (
	// glidepathFtPerNM is a three-degree glidepath: 318 feet a mile.
	glidepathFtPerNM = 318.0
	// interceptLeadNM is how far inside its present distance an aircraft
	// still flying away from the field is taken to meet the course once it
	// has been turned back; one converging on final meets it at joinNM.
	interceptLeadNM = 2.0
	// aboveGlidepathFt is how far over the glidepath an aircraft may be at
	// the intercept and still come down onto it.
	aboveGlidepathFt = 300.0
	// extendDeg is how far an extension is turned off the reciprocal of the
	// final course, toward the aircraft's own side, so it is not flown down
	// the final it will join.
	extendDeg = 20.0
	// maxExtensions bounds how often one arrival is sent out again.
	maxExtensions = 2
	// lastBaseNM is how far out a base is given whatever the altitude, so an
	// extension does not fly off the scope.
	lastBaseNM = interceptMaxNM - 3
	// widenedNM is how far out an arrival too near the final for its base is widened.
	// It has the room long before: at 245 knots it gains 1.4 miles beside the final a minute,
	// and needs four at most. Beyond it a base is given whatever the room, so that nobody
	// goes out without end.
	widenedNM = interceptMaxNM + 13
)

// glidepathFt is the altitude of the glidepath a number of miles from the
// threshold: the steep one the procedure publishes, or three degrees from the
// field's own elevation.
func (f *final) glidepathFt(outboundNM float64) float64 {
	outboundNM = math.Max(outboundNM, 0)
	if f.steep.ftPerNM > 0 {
		return f.steep.fixFt + (outboundNM-f.steep.fixNM)*f.steep.ftPerNM
	}
	return f.field.ElevationFt + outboundNM*glidepathFtPerNM
}

// glidepathNM is how far from the threshold the glidepath is at an altitude.
func (f *final) glidepathNM(altitudeFt float64) float64 {
	if f.steep.ftPerNM > 0 {
		return f.steep.fixNM + (altitudeFt-f.steep.fixFt)/f.steep.ftPerNM
	}
	return (altitudeFt - f.field.ElevationFt) / glidepathFtPerNM
}

// tooHigh reports an aircraft that turned in now would meet the final course
// above the glidepath. One already at or below the altitude it joins at never
// is, whatever the field's elevation says.
func (f *final) tooHigh(ownship contract.AircraftState) bool {
	return f.excessFt(ownship) > 0
}

// The height still to come off before the join.
//
// An aircraft is too high when the height it will still have at the join is,
// not the height it has now: the miles of the intercept are flown at a normal
// descent (FAA JO 7110.65 4-8-1), never below the altitude it is held at until
// established.

// joinAhead is where an aircraft turned in now meets final, in miles from the
// threshold, and how far it flies to get there.
func (f *final) joinAhead(ownship contract.AircraftState) (joinNM, milesNM float64) {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	join := f.joinNM(ownship)
	if !f.converging(ownship) {
		join = outbound - interceptLeadNM
	}
	return join, math.Hypot(outbound-join, left)
}

// heightAtJoinFt is the altitude an aircraft turned in now has when it meets
// final, coming down at a normal rate on the way and never below the
// altitude it is held at until established.
func (f *final) heightAtJoinFt(ownship contract.AircraftState) float64 {
	_, miles := f.joinAhead(ownship)
	return math.Min(ownship.AltitudeFtMSL,
		math.Max(ownship.AltitudeFtMSL-miles*normalDescentFtPerNM, float64(f.joinAltitude(ownship))))
}

// pastDownwind reports an aircraft already further out than the point its
// downwind turns in at, and beside final rather than on it. The downwind's
// heading would point it back in toward the field from there and take away the
// miles it needs to come down in.
func (f *final) pastDownwind(ownship contract.AircraftState) bool {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return outbound >= f.gate(ownship)-1 && math.Abs(left) > interceptLateralNM
}

// extendFirst reports an aircraft too high to come down to where its
// approach is joined on a base turned from where it is, and with the room to
// lose the rest on the way out first.
func (f *final) extendFirst(ownship contract.AircraftState) bool {
	join := f.joinAltitude(ownship)
	if join <= 0 {
		return false
	}
	outbound, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	excess := ownship.AltitudeFtMSL - float64(join) - f.trackMilesVia(ownship, outbound)*normalDescentFtPerNM
	return excess > 0 && extensionCovers(outbound, excess)
}

// excessFt is how far above the glidepath at its join an aircraft is, past
// what tooHigh allows: what an extension or a three-sixty has to take off.
// Nothing for one at or below the altitude it joins at.
func (f *final) excessFt(ownship contract.AircraftState) float64 {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	onIt := outbound > 0 && math.Abs(left) <= establishedNM && math.Abs(angleBetween(ownship.HeadingDeg, f.trueCourse)) <= establishedDeg
	if ownship.AltitudeFtMSL <= float64(max(f.interceptFt+f.parallelFt, f.joinGroundFt))+aboveGlidepathFt ||
		!onIt && ownship.AltitudeFtMSL <= float64(f.joinAltitude(ownship))+aboveGlidepathFt {
		return 0
	}
	if onIt {
		// The sector altitude is where it joins, and it has: what is left is the glidepath.
		return ownship.AltitudeFtMSL - f.glidepathFt(outbound) - aboveGlidepathFt
	}
	join, _ := f.joinAhead(ownship)
	return f.heightAtJoinFt(ownship) - f.glidepathFt(join) - aboveGlidepathFt
}

// extensionCovers reports whether an extension from outbound miles out can lose
// excess feet before it reaches the last base: out and back again, lastBaseNM
// at the furthest. Where it cannot, the extension is only a turn away and a
// turn back, repeated with the aircraft still too high, and the three-sixty is
// what loses the height.
func extensionCovers(outbound, excess float64) bool {
	return excess <= 2*(lastBaseNM-outbound)*normalDescentFtPerNM
}

// extendHeading is the true heading that takes an aircraft away from the
// field to lose height: the reciprocal of the final course, turned toward the
// side of it the aircraft is on.
func (f *final) extendHeading(ownship contract.AircraftState) float64 {
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	outbound := f.trueCourse + 180
	if left >= 0 {
		return math.Mod(outbound+extendDeg, 360)
	}
	return math.Mod(outbound-extendDeg+360, 360)
}

// baseOvershootNM is how far beyond the intercept window an aircraft this
// position turned onto a base may be and still be turned in from it. A base
// given near the edge of the window can be rolled out on outside it, and the
// turn in completes that vector: without the margin the aircraft would fly
// through the final course.
const baseOvershootNM = 8

// onItsBase reports an aircraft on the base this position gave, pointed at
// final, within the overshoot of the window.
func (f *final) onItsBase(ownship contract.AircraftState, base bool) bool {
	if !base {
		return false
	}
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return outbound >= interceptMinNM && outbound <= interceptMaxNM+baseOvershootNM &&
		math.Abs(left) <= interceptLateralNM && f.converging(ownship)
}

// offsetLocalizerDeg is how far a localizer's course may lie from the
// centreline before final is flown on the localizer rather than the runway.
// Inside it the two are the same course drawn twice, to the rounding of a
// published degree.
const offsetLocalizerDeg = 2.0

// flownOnLocalizer is an approach whose final is the localizer's course: an
// ILS, a localizer, an LDA or an IGS. A back course is flown on the reverse of
// it, and is left on the runway.
func flownOnLocalizer(procedure contract.Procedure) bool {
	switch procedure.Approach {
	case contract.ApproachILS, contract.ApproachLocaliser, contract.ApproachLDA, contract.ApproachIGS:
		return true
	}
	return false
}

// alongLocalizer is final moved onto an offset localizer's course.
//
// At most fields the localizer runs down the centreline and nothing changes.
// Where it does not, as for Washington National's LDA to 19, the course an
// aircraft is vectored to intercept is the localizer's, through its antenna,
// and the point final is measured from is where that course passes the
// threshold.
func (f *final) alongLocalizer(localizer contract.Localizer) final {
	out := *f
	if math.Abs(angleBetween(out.trueCourse, localizer.CourseTrueDeg)) <= offsetLocalizerDeg {
		return out
	}
	radians := localizer.CourseTrueDeg * math.Pi / 180
	unitEast, unitNorth := math.Sin(radians), math.Cos(radians)
	localizerPosition := localizer.Position()
	east, north := localizerPosition.OffsetMeters(geo.At(out.thresholdLat, out.thresholdLon))
	along := east*unitEast + north*unitNorth
	latitude := localizer.LatitudeDeg + along*unitNorth/metersPerDegreeLatitude
	longitude := localizer.LongitudeDeg + along*unitEast/(metersPerDegreeLatitude*math.Cos(localizer.LatitudeDeg*math.Pi/180))
	out.thresholdLat, out.thresholdLon = latitude, longitude
	out.unitEast, out.unitNorth = unitEast, unitNorth
	out.trueCourse = math.Mod(localizer.CourseTrueDeg+360, 360)
	// The variation was read against the runway's course, and the course the
	// procedure publishes is the localizer's: read it again against that, or
	// take the field's own where it is known.
	if out.field.MagneticVariationKnown {
		out.variation = out.field.MagneticVariationDeg
	} else if course, _ := publishedFinal(out.procedure); course > 0 {
		out.variation = angleBetween(out.trueCourse, float64(course))
	}
	return out
}
