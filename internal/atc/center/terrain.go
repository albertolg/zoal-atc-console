package center

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The ground under an aircraft this position took off its published route.
//
// While an IFR aircraft flies a heading or a direct it was given, the controller
// and not the pilot keeps it clear of the ground (Doc 4444 8.6.5.2; FAA JO
// 7110.65 4-5-6, 5-6-1). Center planned every arrival down to ten thousand feet
// and stepped an aircraft down from traffic a thousand feet at a time, and read
// no minimum for either. Queenstown's hills stand at 9,900 feet thirty-seven
// miles out (docs/architecture/terrain.md).
//
// Three things are this position's to keep clear: an aircraft on a heading, one
// cleared direct, and one deviating around weather. Which of them an aircraft is
// comes from this position's own record (ownWays). An airway, a route or an
// arrival flown as filed or as cleared is never asked about: its published
// altitudes are its minimum, and an altitude published at a fix is never raised.
//
// What is done, in order:
//   - the level clears the ground all the way: it is given, with nothing said;
//   - the ground is in the way of a descent: the descent to the minimum of the
//     whole way now, and the rest once past it. The rest is a level owed, which
//     is what this position already does for traffic (owedLevel);
//   - the ground is above the aircraft: a climb said with the direct, where the
//     level is this position's to give, separated, and reached in time;
//   - none of those: the direct is not given, and the aircraft stays as it is.
//
// An answer of nothing known, or no terrain at all, changes nothing. Most
// aircraft here are far above every minimum, so the altitude is compared first
// and the port is asked only where the answer could matter.

const (
	// highestMinimumFt is above any minimum there is: Everest is 29,032 feet,
	// and no state found so far asks for more than 3,000 over the ground. An
	// aircraft that stays above it is asked nothing about.
	highestMinimumFt = 32100
	// directHorizon is how far along a direct is looked at: all of it, up to an
	// hour. Nothing looks again once the direct is given, so this is longer than
	// the minutes a heading is projected.
	directHorizon = time.Hour
	// climbSample is how finely a climb is compared with the ground under it.
	climbSample = 30 * time.Second
	// turnSample is how finely the turn onto a direct is followed, and
	// turnedDeg how near the bearing counts as out of it.
	turnSample = 10 * time.Second
	turnedDeg  = 5.0
	// publishedNearNM is how close to a fix an altitude published at it holds.
	// Wider than any minimum here looks, it is what keeps ground beside an
	// arrival from raising the arrival.
	publishedNearNM = 5.0
	// deviationDeg is how far off its track an aircraft deviating around
	// weather is taken to go.
	deviationDeg = 20.0
	// anotherStepFt is the least further descent worth a transmission while the
	// rest is still owed. The minimum ahead falls a thousand feet at a time as
	// high ground passes, and saying each one is a frequency full of steps.
	anotherStepFt = 3000
)

// heldBy is what keeps a level from being given. It is also the reason the
// refusal is recorded with.
type heldBy string

const (
	heldByNothing heldBy = ""
	heldByTraffic heldBy = "traffic"
	heldByTerrain heldBy = "terrain"
)

// way is how an aircraft is going to fly, and for how long.
type way struct {
	path  contract.Path
	lasts time.Duration
}

// ownWays is each way this aircraft is going that this position, and not a
// published route, answers for. Nothing for an aircraft on its route.
//
// Both a direct and the entry point of an arrival assigned to the aircraft can
// be ahead at once, and the record does not say which was said last, so both
// count. A fix behind the aircraft is a direct that is over.
func (m *Module) ownWays(ctx context.Context, state State, input contract.Input, levelFt int) []way {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if m.terrain == nil || ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return nil
	}
	if diverting(state) {
		if m.airports == nil {
			return nil
		}
		field, found, err := m.airports.Airport(ctx, state.Emergency.Airport)
		if err != nil || !found {
			return nil
		}
		return []way{straightTo(ownship, field.Position())}
	}
	if state.OnVector != nil {
		return []way{{ownship.Vectored(m.trueHeading(ctx, ownship, state.OnVector.HeadingDeg)), levellingOff(ownship, levelFt)}}
	}
	var ways []way
	if state.Deviating {
		ways = append(ways, way{ownship.Vectored(trackOf(ownship)), levellingOff(ownship, levelFt)})
	}
	if direct, ahead := m.wayDirect(ctx, input, state.Direct); ahead {
		ways = append(ways, direct)
	}
	if !strings.EqualFold(state.ArrivalVia, state.Direct) {
		if entry, ahead := m.wayDirect(ctx, input, state.ArrivalVia); ahead {
			ways = append(ways, entry)
		}
	}
	return ways
}

// wayDirect is the way straight to a fix still ahead on the route, and on
// toward the point after it, because an aircraft turns onto the next leg before
// the fix. Not past a fix on the arrival: what follows it has altitudes of its
// own.
func (m *Module) wayDirect(ctx context.Context, input contract.Input, fix string) (way, bool) {
	if fix == "" || input.World.Ownship.GroundspeedKts <= 0 {
		return way{}, false
	}
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return way{}, false
	}
	for i := next; i < len(points); i++ {
		if !strings.EqualFold(points[i].ident, fix) {
			continue
		}
		to := []geo.Point{geo.At(points[i].latitude, points[i].longitude)}
		if i+1 < len(points) && !points[i].arrival && !points[i+1].arrival {
			to = append(to, geo.At(points[i+1].latitude, points[i+1].longitude))
		}
		return straightTo(input.World.Ownship, to...), true
	}
	return way{}, false
}

// straightTo is the turn toward a point, the line to it, and on along any
// others. The turn counts: at 440 knots turning back the way it came takes an
// airliner twelve miles to the side.
func straightTo(ownship contract.AircraftState, to ...geo.Point) way {
	ownshipPosition := ownship.Position()
	bearing := ownshipPosition.BearingTo(to[0])
	turn := ownship.Vectored(bearing)
	turning := time.Duration(0)
	for ; turning < contract.UnplannedVector; turning += turnSample {
		here := turn(turning)
		flown := here.BearingTo(turn(turning + time.Second))
		if math.Abs(math.Remainder(flown-bearing, 360)) < turnedDeg {
			break
		}
	}
	line := append([]geo.Point{turn(turning)}, to...)
	miles := 0.0
	for i := range to {
		miles += line[i].DistanceNM(line[i+1])
	}
	straight := time.Duration(miles / ownship.GroundspeedKts * float64(time.Hour))
	return way{lasts: min(turning+straight, directHorizon), path: func(elapsed time.Duration) geo.Point {
		if elapsed < turning {
			return turn(elapsed)
		}
		return geo.PointAlong(line, ownship.GroundspeedKts*(elapsed-turning).Hours())
	}}
}

// levellingOff is how long a level is looked at ahead: until the aircraft
// reaches it and a few minutes there. It is the same prediction for the ground
// as for traffic.
func levellingOff(ownship contract.AircraftState, levelFt int) time.Duration {
	return checkedAhead.To(ownship, levelFt)
}

// trackOf is the way the aircraft is moving, true.
func trackOf(ownship contract.AircraftState) float64 {
	if ownship.GroundTrackKnown {
		return ownship.GroundTrackDeg
	}
	return ownship.HeadingDeg
}

// trueHeading is an assigned heading, which is magnetic, made true. With no
// variation installed it is the way the aircraft is already going: it is on the
// heading by the time this position has it, and thirteen degrees at Ottawa is
// further out than its track.
func (m *Module) trueHeading(ctx context.Context, ownship contract.AircraftState, magneticDeg int) float64 {
	if m.magnetic != nil {
		if variation, found, err := m.magnetic.Variation(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg); err == nil && found {
			return math.Mod(float64(magneticDeg)+variation+360, 360)
		}
	}
	return trackOf(ownship)
}

// minimumAlong is the lowest altitude for every one of these ways. Unknown
// where nothing answers for any of them.
func (m *Module) minimumAlong(ctx context.Context, input contract.Input, ways ...way) contract.TerrainMinimum {
	var highest contract.TerrainMinimum
	if m.terrain == nil {
		return highest
	}
	for _, flown := range ways {
		// No Radar: a centre sees through several at once.
		answer, err := m.terrain.Minimum(ctx, contract.TerrainQuery{
			Path: flown.path.For(flown.lasts), Country: input.Station.Country})
		if err != nil || !answer.Known() {
			continue
		}
		if !highest.Known() || answer.AltitudeFt > highest.AltitudeFt {
			highest = answer
		}
	}
	return highest
}

// thousandAbove is a minimum as a level this position gives: the thousand at or
// above it.
func thousandAbove(feet int) int { return (feet + 999) / 1000 * 1000 }

// aboveSea is how high above the sea this aircraft is at a level, which is what
// a minimum is measured in. At a flight level it flies a pressure altitude, and
// on a day of low pressure or cold air that is nearer the ground than it reads.
func aboveSea(ownship contract.AircraftState, levelFt int) float64 {
	return ownship.AboveSeaFt(float64(levelFt), levelFt >= flightLevelFloorFt)
}

// levelOver is the lowest level this position gives that keeps this aircraft at
// or above a minimum.
func levelOver(ownship contract.AircraftState, minimumFt int) int {
	level := thousandAbove(minimumFt)
	for aboveSea(ownship, level) < float64(minimumFt) {
		level += 1000
	}
	return level
}

// groundFloor is the lowest level an aircraft off its published route can be
// brought down to on the way to levelFt, or zero where the ground is not in the
// way of it.
func (m *Module) groundFloor(ctx context.Context, state State, input contract.Input, levelFt int) int {
	ownship := input.World.Ownship
	reached := aboveSea(ownship, levelFt)
	if m.terrain == nil || reached >= highestMinimumFt || reached >= ownship.AltitudeFtMSL {
		return 0
	}
	minimum := m.minimumAlong(ctx, input, m.ownWays(ctx, state, input, levelFt)...)
	if !minimum.Known() || float64(minimum.AltitudeFt) <= reached {
		return 0
	}
	return levelOver(ownship, minimum.AltitudeFt)
}

// steppedOverGround is a planned descent given as far as the ground allows, with
// the rest of it owed. The plan's timing is the whole descent's, and a descent
// not due yet is left as it is: it is asked about when it is given.
func (m *Module) steppedOverGround(ctx context.Context, state State, input contract.Input, plan descentPlan) (descentPlan, bool) {
	if plan.dueInNM > 0 {
		return plan, true
	}
	floor := m.groundFloor(ctx, state, input, plan.targetFt)
	if floor == 0 {
		return plan, true
	}
	level, owned := m.descentTarget(ctx, input, floor)
	if !owned || input.World.Ownship.AltitudeFtMSL <= float64(level+1000) {
		return descentPlan{}, false
	}
	if standing := state.Assigned; standing != nil &&
		(standing.AltitudeFt <= level || (state.WantedOverGround && standing.AltitudeFt-level < anotherStepFt)) {
		return descentPlan{}, false
	}
	// Plainly, and not to be crossed at a fix: the fix was chosen for the whole
	// descent.
	return descentPlan{targetFt: level, owedFt: plan.targetFt, dueInNM: plan.dueInNM}, true
}

// directOver is what the ground asks of a direct to a fix: nothing, a level to
// say with it, or, where clear is false, that it is not given.
//
// via is an aircraft that will have the arrival's altitudes on the way there. It
// starts down before the fix to meet the first of them, so where the ground is
// above that altitude it is held at a level and the arrival's are given once it
// is past (descendVia).
func (m *Module) directOver(ctx context.Context, state State, input contract.Input, fix string, via bool) (levelFt int, clear bool) {
	if m.terrain == nil {
		return 0, true
	}
	going := input.World.Ownship.AltitudeFtMSL
	if !via {
		going = goingTo(state, input.World.Ownship)
	}
	if !via && min(going, input.World.Ownship.AltitudeFtMSL) >= highestMinimumFt {
		return 0, true
	}
	direct, ahead := m.wayDirect(ctx, input, fix)
	if !ahead {
		return 0, true
	}
	levelFt, clear = m.overGround(ctx, input, going, m.minimumAlong(ctx, input, direct), direct)
	if !clear || levelFt > 0 || !via {
		return levelFt, clear
	}
	if minimum, published, below := m.belowGround(ctx, input, fix, shortOf(direct, input.World.Ownship)); below {
		return m.overGround(ctx, input, aboveSea(input.World.Ownship, published), minimum, direct)
	}
	return 0, true
}

// goingTo is how high above the sea an aircraft is on its way to: the level
// assigned, or where it is.
func goingTo(state State, ownship contract.AircraftState) float64 {
	if state.Assigned != nil && state.Assigned.AltitudeFt > 0 {
		return aboveSea(ownship, state.Assigned.AltitudeFt)
	}
	return ownship.AltitudeFtMSL
}

// overGround is the level that keeps an aircraft clear of the ground along the
// ways given, where the one it is going to does not: zero where that one does,
// and not clear where no level can.
func (m *Module) overGround(ctx context.Context, input contract.Input, goingFt float64, minimum contract.TerrainMinimum, ways ...way) (levelFt int, clear bool) {
	present := input.World.Ownship.AltitudeFtMSL
	if math.Abs(present-goingFt) < atLevelFt {
		present = goingFt
	}
	lowest := float64(minimum.AltitudeFt)
	if !minimum.Known() || lowest <= min(present, goingFt) {
		return 0, true
	}
	level := levelOver(input.World.Ownship, minimum.AltitudeFt)
	if present >= lowest {
		// On its way down through the minimum: stopped at it.
		for ; aboveSea(input.World.Ownship, level) < present+1000; level += 1000 {
			if m.givable(ctx, input, level) {
				return level, true
			}
		}
		return 0, false
	}
	if goingFt >= lowest {
		return 0, m.climbsOver(ctx, input, goingFt, ways...)
	}
	for _, level := range []int{level, level + 1000} {
		if m.givable(ctx, input, level) && m.climbsOver(ctx, input, aboveSea(input.World.Ownship, level), ways...) {
			return level, true
		}
	}
	return 0, false
}

// givable is a level this position may give: right for the direction of flight,
// in its own sky, and separated from everybody (4-5-2, 5-5-4).
func (m *Module) givable(ctx context.Context, input contract.Input, levelFt int) bool {
	if wrongDirection(levelFt, m.courseOfFlight(ctx, input)) && !m.arrivingDescent(ctx, input, levelFt) {
		return false
	}
	if _, elsewhere := m.elsewhere(ctx, input, levelFt); elsewhere {
		return false
	}
	_, lost := m.conflict(ctx, input, levelFt)
	return !lost
}

// climbsOver reports an aircraft climbing to a level above the ground under it
// all the way, at the gradient every departure is held to. A level that clears
// the ridge is no use to an aircraft that reaches the ridge first.
func (m *Module) climbsOver(ctx context.Context, input contract.Input, levelFt float64, ways ...way) bool {
	ownship := input.World.Ownship
	for _, flown := range ways {
		for elapsed := time.Duration(0); elapsed < flown.lasts; elapsed += climbSample {
			reached := ownship.ClimbedTo(levelFt, elapsed)
			if reached >= levelFt {
				break
			}
			leg := way{lasts: min(climbSample, flown.lasts-elapsed),
				path: func(after time.Duration) geo.Point { return flown.path(elapsed + after) }}
			if under := m.minimumAlong(ctx, input, leg); under.Known() && float64(under.AltitudeFt) > reached {
				return false
			}
		}
	}
	return true
}

// shortOf is a way as far as the altitude published at the end of it starts to
// hold.
func shortOf(direct way, ownship contract.AircraftState) way {
	direct.lasts -= time.Duration(publishedNearNM / ownship.GroundspeedKts * float64(time.Hour))
	return direct
}

// belowGround reports an arrival whose first altitude from a fix is under the
// minimum on the way there, with both.
//
// The mesh only. The grid is one number for sixty miles, and against an altitude
// published for the fix itself it is the worse evidence.
func (m *Module) belowGround(ctx context.Context, input contract.Input, fix string, flown way) (contract.TerrainMinimum, int, bool) {
	published := m.arrivalAltitudeFrom(ctx, input, fix)
	if published == 0 || flown.lasts <= 0 {
		return contract.TerrainMinimum{}, published, false
	}
	minimum := m.minimumAlong(ctx, input, flown)
	return minimum, published, minimum.Basis == contract.TerrainMesh &&
		float64(minimum.AltitudeFt) > aboveSea(input.World.Ownship, published)
}

// arrivalAltitudeFrom is the first altitude the arrival publishes at or after a
// fix, or from its start where the fix is before it. Zero where it publishes
// none.
func (m *Module) arrivalAltitudeFrom(ctx context.Context, input contract.Input, fix string) int {
	procedure, field, filed := m.arrival(ctx, input)
	if !filed {
		return 0
	}
	runway, _ := m.runwayInUse(ctx, input, field)
	first, reached := 0, 0
	passed := false
	for _, leg := range arrivalPath(procedure, runway, m.arrivalTransition(ctx, input, procedure)) {
		if leg.Vectored() {
			break
		}
		passed = passed || strings.EqualFold(leg.Fix, fix)
		if leg.AltitudeFt <= 0 {
			continue
		}
		if first == 0 {
			first = leg.AltitudeFt
		}
		if passed && reached == 0 {
			reached = leg.AltitudeFt
		}
	}
	if passed {
		return reached
	}
	return first
}

// viaOverGround reports an arrival whose altitudes the aircraft would start down
// to before it is on the arrival, over ground higher than they are. They are
// given once it is past, and it is stepped down until then.
func (m *Module) viaOverGround(ctx context.Context, state State, input contract.Input) bool {
	ownship := input.World.Ownship
	if m.terrain == nil || ownship.GroundspeedKts <= 0 {
		return false
	}
	if state.OnVector != nil || state.Deviating {
		fix, found := m.arrivalFixAhead(ctx, input)
		if !found {
			return false
		}
		heading := trackOf(ownship)
		if state.OnVector != nil {
			heading = m.trueHeading(ctx, ownship, state.OnVector.HeadingDeg)
		}
		_, _, below := m.belowGround(ctx, input, fix, way{ownship.Vectored(heading), contract.UnplannedVector})
		return below
	}
	for _, fix := range []string{state.Direct, state.ArrivalVia} {
		if direct, ahead := m.wayDirect(ctx, input, fix); ahead {
			if _, _, below := m.belowGround(ctx, input, fix, shortOf(direct, ownship)); below {
				return true
			}
		}
	}
	return false
}

// deviationWay is the way an aircraft deviating to one side of its track goes.
func deviationWay(ownship contract.AircraftState, offDeg float64, levelFt int) way {
	return way{ownship.Vectored(trackOf(ownship) + offDeg), levellingOff(ownship, levelFt)}
}

// withLevel puts the level the ground asks for in front of a heading or a
// direct: "climb and maintain one four thousand, cleared direct EASTB". One
// transmission and one readback. A descent it stops is owed the rest.
func (m *Module) withLevel(rec *recorder, state State, input contract.Input, levelFt int,
	words contract.Words, elements []contract.Element) (contract.Words, []contract.Element, []contract.TimerChange) {

	if levelFt == 0 {
		return words, elements, nil
	}
	ownship := input.World.Ownship
	callsign := input.Flight.Callsign
	level := address(callsign, then(assignWords(verbTo(levelFt, ownship.AltitudeFtMSL), levelFt, input.Station.Standard()), "."))
	given, timers := m.levelOverGround(rec, state, input, levelFt, contract.PhraseOf(level))
	return together(callsign, level, words), append(given, elements...), timers
}

// levelOverGround records a level the ground asks for, with the element that
// says it and the clock of the level it replaces stopped. A descent it stops is
// owed the rest.
func (m *Module) levelOverGround(rec *recorder, state State, input contract.Input, levelFt int,
	said contract.Phrase) ([]contract.Element, []contract.TimerChange) {

	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: Assignment{
		ID: input.TransmissionID(), AltitudeFt: levelFt, Phrase: said}})
	var timers []contract.TimerChange
	if standing := state.Assigned; standing != nil {
		if !state.DescendVia && state.WantedFt == 0 && standing.AltitudeFt < levelFt &&
			float64(standing.AltitudeFt) < input.World.Ownship.AltitudeFtMSL-atLevelFt {
			rec.Add(eventLevelOwed, levelOwed{AltitudeFt: standing.AltitudeFt, OverGround: true})
		}
		if !standing.ReadBack {
			timers = append(timers, readbacks.Cancel(standing.ID))
		}
	}
	return []contract.Element{levelElement(input, levelFt)}, timers
}
