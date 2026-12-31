package approach

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Speed control, for the sequence.
//
// A controller adjusts speed to achieve or keep "required or desired spacing",
// keeps adjustments to the minimum necessary, avoids ones that alternately
// slow and speed an aircraft up, terminates them when they are no longer
// needed, and leaves an aircraft clean as long as circumstances permit (FAA JO
// 7110.65 5-7-1). The spacing is built while the arrivals are still
// converging: an arrival is slowed because another will reach the same runway
// first, measured in the miles each still has to fly to it.
//
// The speeds are the floors for an arriving turbojet, stepped down as it comes
// in, and the floors are the state's (docs/national-standards.md):
//   - FAA JO 7110.65 5-7-3: not less than 250 knots above 10,000 feet, 210
//     below, and 170 within twenty flying miles of the threshold;
//   - NAV CANADA, as the TC AIM (RAC 9.7.3) publishes it: 250 at or above
//     10,000 feet and 210 below while 20 NM or more from the airport, and
//     160 for a turbojet inside 20 NM;
//   - ICAO Doc 4444 4.6.3.5: below FL 150 a turbojet may be slowed to not
//     less than 220 knots, "very close to the minimum speed of turbojet
//     aircraft in a clean configuration", and arriving aircraft are left
//     clean as long as possible. Only minor adjustments of 20 knots are used
//     on intermediate and final approach (4.6.3.6), and none after 4 NM
//     (4.6.3.7).
//   - the UK's CAP 493 (Section 1 Chapter 12 2.4, 2.5): below FL 150 not less
//     than 210 knots, 200 for a propeller aircraft, until within 20 track
//     miles of the threshold, then between 150 and 180; none after 4 NM.
//
// The steps stepsFor builds from them:
//   - 250 high;
//   - 210 below 10,000 feet, 220 below FL 150 under ICAO, 210 below FL 150 in
//     the UK;
//   - 180 inside twenty flying miles of the threshold, above every floor there;
//   - 170 until five miles, restated after the approach clearance because the
//     clearance cancels any speed said before it (5-7-1, RAC 9.7.3). It ends
//     outside the limits after which no speed may be assigned.
//
// Every one is a multiple of ten (4.6.1.6, RAC 9.7.3, CAP 493 1.3).
//
// A propeller aircraft is slowed the same way at its own floors. One already
// that slow is told nothing. The one slowed is always the one behind, so
// slowing a propeller aircraft never closes a gap.
//
// An arrival with nobody ahead in the sequence is given no speed for spacing;
// only, on its downwind, the speed its turn onto final needs (turnSpeed). The
// 250-knot limit below 10,000 feet is the pilot's (14 CFR 91.117), and an
// arrival that is high is given the miles to come down in rather than a speed.

const (
	// highKts, downwindKts and baseKts are the speeds a turbojet is slowed to
	// in the sequence: 5-7-3's floor above 10,000 feet, its floor below, and
	// inside terminalSpeedNM of the threshold what a jet flies a base at,
	// ten knots above the floor there.
	highKts     = 250
	downwindKts = 210
	baseKts     = 180
	// cleanKts and cleanFt are ICAO's in place of downwindKts and highFt:
	// two two zero below FL 150 (Doc 4444 4.6.3.5). The UK keeps two one zero
	// and moves the line to FL 150 too (CAP 493 1.12 2.4).
	cleanKts = 220
	cleanFt  = 15000
	// finalKts is the speed it is held at on final, until five miles: 5-7-3's
	// floor inside twenty miles of the threshold.
	finalKts = 170
	// propDownwindKts, propBaseKts and propFinalKts are a propeller aircraft's
	// in place of downwindKts, baseKts and finalKts: 5-7-3's and CAP 493's
	// two hundred outside twenty miles, ten above their one five zero inside
	// them, and the one five zero itself with the clearance.
	propDownwindKts = 200
	propBaseKts     = 160
	propFinalKts    = 150
	// climbingFt is how far above an aircraft the level it was assigned has to
	// be before it is climbing to it, and so not landing ahead of anybody.
	climbingFt = 500.0
	// highFt is where the floor of two five zero ends.
	highFt = 10000
	// terminalSpeedNM is 5-7-3's twenty flying miles from the threshold.
	terminalSpeedNM = 20.0
	// sequenceNM is how close behind another arrival, in flying miles to the
	// runway, an arrival is slowed. A jet at 250 knots closes about a mile
	// every half minute on one slowing to land at 140, so it uses up twenty
	// miles before the one ahead is on the ground.
	sequenceNM = 20.0
	// resumeNM is how far behind the nearest arrival ahead an aircraft has to
	// have fallen before a speed it was given is no longer needed: half as
	// far again as sequenceNM, so a gap growing and shrinking around one line
	// does not slow the aircraft, release it and slow it again.
	resumeNM = 30.0
	// spacingNM is how close behind the arrival ahead another can be turned on
	// before its speed is held to five miles. A fast jet closes several miles
	// on the final, so this is well above the separation minimum.
	spacingNM = 15.0
	// onFinalLateralNM and onFinalDeg are an aircraft on the final course:
	// within a mile and a half of it and flying along it.
	onFinalLateralNM = 1.5
	onFinalDeg       = 30.0
	// alreadySlowKts is how close to an assigned speed an aircraft may be and
	// still count as already flying it.
	alreadySlowKts = 5
	// sequenceRadiusNM and sequenceCeilingFt are where another aircraft can be
	// and still be an arrival in this runway's sequence.
	sequenceRadiusNM  = 45.0
	sequenceCeilingFt = 15000.0
	// departingNM is the circle round the threshold inside which an aircraft
	// not on the final is taken for one departing or going round, never one
	// landing ahead of anybody.
	departingNM = 5.0
	// towardFieldDeg is how far off the bearing to the threshold an aircraft's
	// track can be and still be inbound.
	towardFieldDeg = 60.0
	// downwindDeg and downwindLateralNM are an aircraft on a downwind: flying
	// the reciprocal of the final course, beside it.
	downwindDeg       = 30.0
	downwindLateralNM = 8.0
	// downwindLeastLateralNM is the closest beside final a downwind is flown.
	// An aircraft flying away closer to the centreline than this is departing
	// or going round.
	downwindLeastLateralNM = 2.5
	// departingFpm is a climb no arrival flies: a target climbing at least
	// this fast is departing or going round.
	departingFpm = 500.0
	// speedStandsFor is the least time a speed given for the sequence stands
	// before it is ended: 5-7-1 says to avoid adjustments that alternately
	// slow and speed an aircraft up.
	speedStandsFor = 2 * time.Minute
)

// flyingMiles is how far an aircraft has still to fly to the threshold, the
// way it will be brought there: down the final from where it is on it, down
// the intercept from where it is converging on it, and otherwise by a downwind
// turning in gateOut miles out.
func (f *final) flyingMiles(aircraft contract.AircraftState, gateOut float64) float64 {
	out, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	off := math.Abs(angleBetween(aircraft.HeadingDeg, f.trueCourse))
	if out > 0 && math.Abs(left) <= onFinalLateralNM && off <= onFinalDeg {
		return out
	}
	if out >= interceptMinNM && out <= interceptMaxNM && math.Abs(left) <= interceptLateralNM && off <= convergingDeg {
		return milesIn(out, left)
	}
	return f.trackMilesVia(aircraft, gateOut) + gateOut
}

// milesIn is how far an aircraft this far out and beside the final has to fly, down the
// intercept to the course and along it.
func milesIn(out, left float64) float64 {
	join := math.Max(joinFrom(out, left), 0)
	return math.Hypot(out-join, left) + join
}

// turnedInMiles is ownMiles without its step at interceptMaxNM. That counts one beyond it
// by a downwind, about five miles more than straight in, though one already cleared is
// turning in from there.
func (f *final) turnedInMiles(aircraft contract.AircraftState) float64 {
	out, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	if out > interceptMaxNM && math.Abs(left) <= interceptLateralNM && f.converging(aircraft) {
		return milesIn(out, left)
	}
	return f.ownMiles(aircraft)
}

// ownMiles is this arrival's flying miles, by the downwind its vectors fly.
func (f *final) ownMiles(ownship contract.AircraftState) float64 {
	return f.flyingMiles(ownship, f.gate(ownship))
}

// trackState is a radar track in the shape flyingMiles reads.
func trackState(track contract.Track) contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg,
		AltitudeFtMSL: track.AltitudeFtMSL, HeadingDeg: track.GroundTrackDeg,
	}
}

// arriving reports a track that is landing on this runway as far as the radar
// can tell: on its final, converging on it, on a downwind beside it, or inbound
// toward the field low enough to be descending into it.
func (f *final) arriving(track contract.Track) bool {
	if track.OnGround || track.AltitudeFtMSL <= 0 || track.AltitudeFtMSL > sequenceCeilingFt {
		return false
	}
	if track.VerticalSpeedFpm >= departingFpm {
		// Climbing: departing or going round, never landing ahead of anybody.
		return false
	}
	threshold := geo.At(f.thresholdLat, f.thresholdLon)
	distance := threshold.DistanceNM(track.Position())
	if distance > sequenceRadiusNM {
		return false
	}
	out, left := f.position(track.LatitudeDeg, track.LongitudeDeg)
	off := math.Abs(angleBetween(track.GroundTrackDeg, f.trueCourse))
	switch {
	case out > 0 && math.Abs(left) <= onFinalLateralNM && off <= onFinalDeg:
		return true
	case distance < departingNM:
		return false
	case out >= interceptMinNM && out <= interceptMaxNM && math.Abs(left) <= interceptLateralNM && off <= convergingDeg:
		return true
	case 180-off <= downwindDeg && math.Abs(left) >= downwindLeastLateralNM && math.Abs(left) <= downwindLateralNM &&
		out >= -departingNM && out <= interceptMaxNM:
		return true
	}
	trackPosition := track.Position()
	return math.Abs(angleBetween(track.GroundTrackDeg, trackPosition.BearingTo(threshold))) <= towardFieldDeg
}

// inSequence is another arrival to this runway and the miles it has still to
// fly to it.
type inSequence struct {
	track contract.Track
	miles float64
}

// sequence is every other arrival to this runway. Vectored are the aircraft
// this role is known to be working.
func (f *final) sequence(input contract.Input, vectored map[string]bool) []inSequence {
	var arrivals []inSequence
	for _, track := range input.World.Tracks {
		if !f.arriving(track) && !(vectored[track.FlightID] && f.inPattern(track)) {
			continue
		}
		state := trackState(track)
		arrivals = append(arrivals, inSequence{track: track, miles: f.flyingMiles(state, f.leastGate(state))})
	}
	return arrivals
}

// leader is the arrival one with own miles to go follows to the runway: of
// those with fewer, the one with the most. The gap is the difference.
func leader(own float64, arrivals []inSequence) (contract.Track, float64, bool) {
	best, found := inSequence{}, false
	for _, other := range arrivals {
		if other.miles < own && (!found || other.miles > best.miles) {
			best, found = other, true
		}
	}
	return best.track, own - best.miles, found
}

// inPattern reports a track out along this final where arrivals are vectored
// onto it, whatever way it is pointing. One on its way to the downwind at a
// slant, or sent out again to make room, flies in none of the directions
// arriving knows. It is asked only of an aircraft this role is working.
func (f *final) inPattern(track contract.Track) bool {
	if track.OnGround || track.AltitudeFtMSL <= 0 || track.AltitudeFtMSL > sequenceCeilingFt ||
		track.VerticalSpeedFpm >= departingFpm {
		return false
	}
	out, left := f.position(track.LatitudeDeg, track.LongitudeDeg)
	return out >= departingNM && out <= interceptMaxNM && math.Abs(left) <= downwindLateralNM
}

// sequenceSteps are the speeds an arrival is stepped down through in the
// sequence: high above highFt, downwind below it while more than twenty flying
// miles out, base inside them, and final, restated with the approach
// clearance until five miles.
type sequenceSteps struct {
	highFt                      float64
	high, downwind, base, final int
}

// stepsFor is the state's steps for the aircraft's engine class, read from
// the published characteristics. Nothing for a type they do not class, or a
// helicopter, which is not sequenced to a runway here.
//
//   - Turbojet: 250 high; 210 below 10,000 feet under the FAA and in Canada
//     (5-7-3, RAC 9.7.3), 220 below FL 150 under ICAO (4.6.3.5), 210 below
//     FL 150 in the UK (CAP 493 1.12 2.4); 180 inside twenty flying miles,
//     170 with the clearance.
//   - Propeller: 200 outside twenty flying miles under the FAA (5-7-3) and
//     the UK (CAP 493 1.12 2.4), 210 in Canada, which publishes one floor for
//     every aircraft out there (RAC 9.7.3) and asks a slower one only to
//     match the aircraft ahead; 160 inside twenty miles, above the FAA's and
//     the UK's 150 and Canada's 120; 150 with the clearance. Doc 4444 gives no
//     propeller figure, and the FAA's are used.
func (m *Module) stepsFor(ctx context.Context, input contract.Input) (sequenceSteps, bool) {
	standard := m.standard(ctx, input)
	switch m.engine(ctx, input.World.Ownship) {
	case "jet":
		steps := sequenceSteps{highFt: highFt, high: highKts, downwind: downwindKts, base: baseKts, final: finalKts}
		switch standard {
		case contract.StandardICAO:
			steps.highFt, steps.downwind = cleanFt, cleanKts
		case contract.StandardUK:
			steps.highFt = cleanFt
		}
		return steps, true
	case "turboprop", "piston":
		steps := sequenceSteps{highFt: highFt, high: highKts, downwind: propDownwindKts, base: propBaseKts, final: propFinalKts}
		switch standard {
		case contract.StandardCanada:
			steps.downwind = downwindKts
		case contract.StandardICAO, contract.StandardUK:
			steps.highFt = cleanFt
		}
		return steps, true
	}
	return sequenceSteps{}, false
}

// engine is the published engine class of the aircraft's type, lower case;
// empty where the type is unknown.
func (m *Module) engine(ctx context.Context, ownship contract.AircraftState) string {
	if m.sizes == nil || strings.TrimSpace(ownship.AircraftType) == "" {
		return ""
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(ownship.AircraftType))
	if !known {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(size.Engine))
}

// sequenceSpeed is the speed an arrival should be slowed to now for the
// arrival ahead of it in the sequence, stepped by where it is; zero with
// nobody close enough ahead, or where it is already that slow.
func (m *Module) sequenceSpeed(ctx context.Context, input contract.Input, f final) int {
	ownship := input.World.Ownship
	steps, sequenced := m.stepsFor(ctx, input)
	if !sequenced {
		return 0
	}
	if _, gap, ahead := m.sequenceLeader(ctx, input, f); !ahead || gap >= sequenceNM {
		return 0
	}
	speed := steps.base
	switch {
	case ownship.AltitudeFtMSL > steps.highFt:
		speed = steps.high
	case f.ownMiles(ownship) > terminalSpeedNM:
		speed = steps.downwind
	}
	if slowerThan(ownship, speed) {
		return 0
	}
	return speed
}

// finalSpeed is the speed held to five miles with the approach clearance: when
// the arrival ahead in the sequence is close enough that this one would close
// on it; zero for none.
//
// None on an approach with a curved final: its turns are drawn for the speeds
// it publishes (FAA JO 7110.65 4-8-1).
func (m *Module) finalSpeed(ctx context.Context, input contract.Input, f final) int {
	if curvedFinal(f.procedure) {
		return 0
	}
	ownship := input.World.Ownship
	steps, sequenced := m.stepsFor(ctx, input)
	if !sequenced || slowerThan(ownship, steps.final) {
		return 0
	}
	if _, gap, ahead := m.sequenceLeader(ctx, input, f); !ahead || gap > spacingNM {
		return 0
	}
	return steps.final
}

// sequenceLeader is the arrival ahead in the sequence.
func (m *Module) sequenceLeader(ctx context.Context, input contract.Input, f final) (contract.Track, float64, bool) {
	return leader(f.ownMiles(input.World.Ownship), m.sequence(ctx, input, f))
}

// sequence is every other arrival to this runway. It leaves out every
// aircraft the shared record says is climbing: one assigned a level more than
// climbingFt above it, or assigned one by Departure. The radar alone cannot
// tell a departure turning crosswind from an arrival on a base.
func (m *Module) sequence(ctx context.Context, input contract.Input, f final) []inSequence {
	if m.levels == nil {
		return f.sequence(input, nil)
	}
	arrivals, vectored := input, map[string]bool{}
	arrivals.World.Tracks = nil
	for _, track := range input.World.Tracks {
		if track.FlightID != "" {
			if assigned, found, err := m.levels.Assigned(ctx, track.FlightID); err == nil && found {
				if assigned.Role == contract.RoleDeparture || float64(assigned.AltitudeFt) > track.AltitudeFtMSL+climbingFt {
					continue
				}
				vectored[track.FlightID] = assigned.Role == contract.RoleApproach
			}
		}
		arrivals.World.Tracks = append(arrivals.World.Tracks, track)
	}
	return f.sequence(arrivals, vectored)
}

// speedsInKnots is a state whose speed phrases carry their unit: Doc 4444's
// "REDUCE SPEED TO (number) KNOTS" (12.4.1.6), and the UK's "reduce speed to
// 210 knots" (CAP 413 6.24).
func speedsInKnots(standard contract.Standard) bool {
	return standard == contract.StandardICAO || standard == contract.StandardUK
}

// slowerThan is an aircraft already at or below a speed, by the airspeed it
// reports. One that reports none is not known to be.
func slowerThan(ownship contract.AircraftState, kts int) bool {
	return ownship.IndicatedAirspeedKts > 0 && ownship.IndicatedAirspeedKts <= float64(kts+alreadySlowKts)
}

// The speeds the arrival publishes.
//
// A pilot flies a published arrival's speeds whatever the altitude clearance,
// because "descend and maintain" cancels its altitudes and leaves its speeds
// in force (FAA JO 7110.65 4-5-7). A vector off the arrival cancels the speeds
// as well (5-7-1, 5-6-2), so the heading that takes the aircraft off it says
// the speed to fly instead, "if necessary". It is necessary when somebody is
// ahead in the sequence: letting the aircraft accelerate only to slow it again
// later is what 5-7-1 says to avoid. With nobody ahead nothing is said.

// speedCall is what to tell an aircraft about its speed.
type speedCall struct {
	kts int
	// orLess restates a published "at or below" speed as one.
	orLess bool
	// resume ends a speed this position assigned; published returns the
	// aircraft to its arrival's own speeds rather than to its normal one.
	resume, published bool
}

// publishedSpeed is the lowest speed the arrival holds the aircraft to now:
// the last one it passed, which a pilot keeps until it is changed, and the
// next one ahead. Only "at" and "at or below" count; a minimum holds nobody
// back. The first bool reports an "at or below" limit, and the second that the
// aircraft is on a published arrival at all.
func (m *Module) publishedSpeed(ctx context.Context, state State, input contract.Input, runway string) (int, bool, bool) {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return 0, false, false
	}
	points, nearest, flying := m.onArrival(ctx, state, input, field, runway)
	if !flying {
		return 0, false, false
	}
	limit := func(leg contract.ProcedureLeg) bool { return leg.SpeedKts > 0 && leg.SpeedRule != "+" }
	speed, orLess := 0, false
	consider := func(leg contract.ProcedureLeg) {
		if speed == 0 || leg.SpeedKts < speed {
			speed, orLess = leg.SpeedKts, leg.SpeedRule == "-"
		}
	}
	for i := nearest; i >= 0; i-- {
		if limit(points[i].leg) {
			consider(points[i].leg)
			break
		}
	}
	for _, ahead := range points[nearest+1:] {
		if limit(ahead.leg) {
			consider(ahead.leg)
			break
		}
	}
	return speed, orLess, true
}

// speedOffArrival is the speed to say with the vector that takes an aircraft
// off its arrival: the sequence's where it is no faster, the arrival's own
// restated where somebody is ahead, and nothing otherwise. A published speed
// is never restated to an aircraft well below it, which would speed it up.
func (m *Module) speedOffArrival(ctx context.Context, state State, input contract.Input, f final) speedCall {
	sequence := m.sequenceSpeed(ctx, input, f)
	published, orLess, flying := m.publishedSpeed(ctx, state, input, f.runway)
	if !flying || published == 0 {
		return speedCall{kts: sequence}
	}
	if _, _, ahead := m.sequenceLeader(ctx, input, f); !ahead {
		return speedCall{kts: sequence}
	}
	if sequence > 0 && sequence <= published {
		return speedCall{kts: sequence}
	}
	if airspeed := input.World.Ownship.IndicatedAirspeedKts; airspeed > 0 &&
		airspeed < float64(published-2*alreadySlowKts) {
		return speedCall{kts: sequence}
	}
	return speedCall{kts: published, orLess: orLess}
}

// speedWords is a speed as it is said: "reduce speed to two one zero" to an
// aircraft faster than it, "maintain two one zero knots" to one already there,
// with "or less" for a published limit restated, and the end of an assigned
// speed (FAA JO 7110.65 5-7-2, 5-7-4; Doc 4444 12.4.1.6).
//
// ICAO's phrase carries its unit, "REDUCE SPEED TO (number) KNOTS"; the FAA's
// leaves it off. "Resume published speed" sends an aircraft back to its
// arrival's speeds under the FAA (5-7-4, where "resume normal speed" is only
// for no published speed underneath) and ICAO (12.4.1.6 k). Canada has no
// such phrase: its "resume normal speed" already leaves the speeds of the
// procedure ahead in force (TC AIM RAC 9.7.3). The UK publishes neither: a
// pilot is "advised when a speed control restriction is no longer required"
// (CAP 493 1.12 1.1), in CAP 413's words "no ATC speed restriction" (6.3),
// and cancelling one leaves the airspace's own limits in force.
func speedWords(ownship contract.AircraftState, call speedCall, standard contract.Standard) contract.Words {
	switch {
	case call.resume && standard == contract.StandardUK:
		return line("no_atc_speed_restriction")
	case call.resume && call.published && standard != contract.StandardCanada:
		return line("resume_published_speed")
	case call.resume:
		return line("resume_normal_speed")
	case call.kts <= 0:
		return nil
	}
	spoken := digits(strconv.Itoa(call.kts))
	airspeed := ownship.IndicatedAirspeedKts
	if airspeed <= 0 {
		// No airspeed reported: the groundspeed says whether the aircraft is
		// being slowed or told to keep to what it flies.
		airspeed = ownship.GroundspeedKts
	}
	if airspeed > float64(call.kts+alreadySlowKts) {
		if speedsInKnots(standard) {
			return line("reduce_speed_knots", "speed", spoken)
		}
		return line("reduce_speed", "speed", spoken)
	}
	if call.orLess {
		return line("maintain_knots_or_less", "speed", spoken)
	}
	return line("maintain_knots", "speed", spoken)
}

// sequencingFinal is the final an arrival is being sequenced for: the one it
// is on vectors for, or before the vectors the one it was told to expect.
func (m *Module) sequencingFinal(ctx context.Context, state State, input contract.Input) (final, bool) {
	if state.Vectoring != nil {
		f, _, drawn := m.vectoredApproach(ctx, input, *state.Vectoring)
		return f, drawn
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting {
		return final{}, false
	}
	return m.finalFor(ctx, input, runway, procedure)
}

// slowDown is a speed on its own, for an identified arrival not yet cleared
// whose heading and altitude stand: slower as it closes on the arrival ahead,
// and the speed ended once it is no longer needed.
//
// Still on its arrival, the arrival's published speeds come first. A sequence
// speed is given there only where it is lower than what the arrival already
// holds the aircraft to, and ending one returns the aircraft to the published
// speeds rather than to its own (5-7-4).
func (m *Module) slowDown(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Approach != nil || state.HandedTo != "" || passing(state, input.Station.Facility) {
		return contract.Outcome{}, false, nil
	}
	f, drawn := m.sequencingFinal(ctx, state, input)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	call := speedCall{kts: m.sequenceSpeed(ctx, input, f)}
	if turn := m.turnSpeed(ctx, state, input, f); turn > 0 && (call.kts == 0 || turn < call.kts) {
		call.kts = turn
	}
	published, flying := 0, false
	if state.Vectoring == nil {
		published, _, flying = m.publishedSpeed(ctx, state, input, f.runway)
		if published > 0 && call.kts >= published {
			call.kts = 0
		}
	}
	switch {
	case call.kts > 0 && (state.SpeedKts == 0 || call.kts < state.SpeedKts):
	case state.SpeedKts > 0 && call.kts == 0 && m.speedNoLongerNeeded(ctx, state, input, f):
		call = speedCall{resume: true, published: flying && published > 0}
	default:
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{
		ID: input.TransmissionID(), SpeedKts: call.kts, SpeedResumed: call.resume, At: input.Since(),
	}
	if previous := state.Assigned; previous != nil {
		assignment.AltitudeFt, assignment.LevelKept = previous.AltitudeFt, true
		assignment.HeadingDeg, assignment.HeadingTrueDeg = previous.HeadingDeg, previous.HeadingTrueDeg
		assignment.HeadingKept = true
	}
	assignment.Phrase = contract.PhraseOf(address(input.Flight.Callsign, then(speedWords(input.World.Ownship, call, m.standard(ctx, input)), ".")))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), m.assignmentElements(ctx, input, assignment, state.Assigned),
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// speedNoLongerNeeded is an assigned speed whose reason has gone: nobody ahead
// in the sequence within resumeNM, and the aircraft still outside the twenty
// miles in which it would only be slowed again for the approach. A speed
// stands for at least speedStandsFor, because a sequence that changes faster
// than that was judged on a target that was never in it.
func (m *Module) speedNoLongerNeeded(ctx context.Context, state State, input contract.Input, f final) bool {
	if f.ownMiles(input.World.Ownship) <= terminalSpeedNM {
		return false
	}
	if state.Vectoring != nil {
		// On vectors the speed stands until the approach clearance: ended on
		// the downwind, it leaves the aircraft too fast for its base.
		return false
	}
	if !state.SpeedAt.IsZero() && input.Since().Sub(state.SpeedAt) < speedStandsFor {
		return false
	}
	_, gap, ahead := m.sequenceLeader(ctx, input, f)
	return !ahead || gap >= resumeNM
}

// The speed for the turn.
//
// The turn from a downwind onto the intercept is about 150 degrees, and at 250
// knots it moves an airliner three and a half miles across, nearly all of the
// four the downwind is flown beside final. An arrival is therefore slowed on
// the downwind whether or not anybody is ahead: once it is below the altitude
// where the downwind speed may be given and too fast to turn, and until the
// approach clearance.

// turnSpeed is the speed an arrival on its downwind is slowed to so the turn
// onto final fits beside it; zero where it already fits, or the aircraft is
// already that slow.
func (m *Module) turnSpeed(ctx context.Context, state State, input contract.Input, f final) int {
	if state.Vectoring == nil || state.Vectoring.Base {
		return 0
	}
	return m.speedForTheTurn(ctx, input, f)
}

// The speed goes with the vector. slowDown speaks only once a heading has been
// read back and flown, which on a short downwind is too late: the aircraft
// would turn base still fast and swing through the localizer. Said with the
// heading, the speed is flown while the aircraft turns (FAA JO 7110.65 5-7-1,
// 5-7-2).

// speedForTheTurn is the speed an arrival on vectors and not yet on its base
// is slowed to so the turn from its downwind onto the intercept fits beside
// final: the state's downwind speed, or its base speed inside twenty flying
// miles of the threshold (5-7-3); zero where the turn already fits at its
// groundspeed, the aircraft is already that slow, or it is still above where
// those speeds may be given.
func (m *Module) speedForTheTurn(ctx context.Context, input contract.Input, f final) int {
	ownship := input.World.Ownship
	if f.converging(ownship) {
		return 0
	}
	steps, sequenced := m.stepsFor(ctx, input)
	if !sequenced {
		// A type nobody publishes an engine for is slowed as a jet is.
		steps = sequenceSteps{highFt: highFt, downwind: downwindKts, base: baseKts}
	}
	if ownship.AltitudeFtMSL > steps.highFt || !tooFastToTurn(ownship.GroundspeedKts) {
		return 0
	}
	speed := steps.downwind
	if f.ownMiles(ownship) <= terminalSpeedNM {
		speed = steps.base
	}
	if slowerThan(ownship, speed) {
		return 0
	}
	return speed
}
