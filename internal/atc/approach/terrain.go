package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The ground under a heading and a level (A91).
//
// While an IFR aircraft flies a heading it was given, the controller and not
// the pilot keeps it clear of the ground (ICAO Doc 4444 8.6.5.2; FAA JO 7110.65
// 5-6-1). The only minimum this position read was the published sector
// altitude, and outside the circle that is drawn for it took the highest sector
// of the field, which says nothing about the ground there: ANZ115 was turned
// onto 125 and down to 11,400 feet thirty-seven miles from Queenstown, beside a
// summit that needs 12,000.
//
// So a heading is looked at along the way it will be flown, round the turn and
// on until the next instruction is due, and so is a level given to an aircraft
// on one. What the ground makes of it is one of these, in order:
//   - the level it has is enough: the heading, as before;
//   - the ground is higher on the way: no lower than that now, and the rest owed
//     until the aircraft is past it;
//   - the ground is above the aircraft: a way round it where this position has
//     one (the downwind carried on, or out on its own side), otherwise the
//     heading with the climb;
//   - the climb does not clear it either: no heading. The aircraft is cleared
//     from its arrival or direct to a fix the approach begins at (A35, A47,
//     A89), and where nothing leads there it keeps what it has and is looked at
//     again with the next report.
//
// It raises a level or refuses a heading, and at a field in mountains it is what
// stands in for the sector altitude (A96). Where final is joined is
// another question with its own answer: the ground there, and not the ridge
// the aircraft is crossing on the way to it, or a mountain thirty miles out
// would move the turn onto final.
//
// A published route or procedure is never looked at, because its own altitudes
// are the minimum. "Descend and maintain" to an aircraft on an arrival cancels
// those altitudes, or goes below the last of them, so that level is this
// position's and is looked at along the arrival.
//
// With no terrain source, or no answer from it, this position decides what it
// decided before there was one.

const (
	// longestVector is how far along a heading the next instruction is looked
	// for.
	longestVector = 15 * time.Minute
	// groundSample is how often a way is looked at.
	groundSample = 10 * time.Second
	// terrainLeadNM is how far off the ground that raises a minimum still is
	// when it first does, at the least: the smallest distance a state's minima
	// are drawn with (FAA JO 7210.3 3-8-1).
	terrainLeadNM = 3.0
	// pastBaseNM is how far past the end of a downwind is looked at with it: a
	// thousand feet of climb.
	pastBaseNM = 5.0
	// turnsEarlyNM is how much sooner than expected an aircraft may turn base
	// and still be clear of the ground.
	turnsEarlyNM = 0.5
	// lateTurn is how far past the final course one turning onto it may be.
	lateTurn = 30 * time.Second
	// betweenSamplesFt is what the ground along a way may be found to need on
	// the next report that it was not on this one, the way being looked at every
	// groundSample from wherever the aircraft is. A descent in mountains is kept
	// that much over it, or it is taken back for a hundred feet.
	betweenSamplesFt = 100
	// arrivalSampleNM is how often a published arrival is looked at.
	arrivalSampleNM = 1.0
)

// way is where an aircraft will be, for as long as this position's last word
// to it is what it is flying.
type way struct {
	path contract.Path
	// until is when the next instruction is due, and latest how long it may be
	// in coming.
	until, latest time.Duration
}

func (w *way) points() []geo.Point { return w.path.For(w.until) }

// unplanned is a way nothing this position has planned ends.
func unplanned(path contract.Path) way {
	return way{path: path, until: contract.UnplannedVector, latest: 2 * contract.UnplannedVector}
}

// wayTo is the way to a place: round the turn and straight there.
func wayTo(ownship contract.AircraftState, to geo.Point) way {
	ownshipPosition := ownship.Position()
	bearing := ownshipPosition.BearingTo(to)
	direct := unplanned(ownship.Vectored(bearing))
	if ownship.GroundspeedKts > 0 {
		hours := ownshipPosition.DistanceNM(to) / ownship.GroundspeedKts
		direct.until = time.Duration(hours * float64(time.Hour))
		direct.latest = direct.until
	}
	return direct
}

// onTrack is an aircraft flying on as the radar shows it.
func onTrack(ownship contract.AircraftState) contract.Path {
	return func(elapsed time.Duration) geo.Point {
		ownshipPosition := ownship.Position()
		return ownshipPosition.Ahead(flownTrack(ownship), ownship.GroundspeedKts, elapsed)
	}
}

// untilDue is how long an aircraft flies a path on a heading before its next
// instruction: in to the final course, where it is turned onto it, or out to
// where its downwind turns base and pastBaseNM beyond, so that a base the
// ground does not allow there is known with the room to do something else.
func (f *final) untilDue(ownship contract.AircraftState, path contract.Path, trueHeading float64) way {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	// A gate further out than a base is otherwise given is where this one turns.
	furthest := math.Max(lastBaseNM, f.gate(ownship))
	base := math.Min(math.Max(f.gate(ownship), outbound)+pastBaseNM, furthest)
	away := math.Abs(angleBetween(trueHeading, f.trueCourse)) > outboundDeg
	flown := unplanned(path)
	reached := false
	for elapsed := time.Duration(0); elapsed <= longestVector; elapsed += groundSample {
		at := path(elapsed)
		out, beside := f.position(at.LatitudeDeg, at.LongitudeDeg)
		switch {
		case !away && out >= interceptMinNM && (math.Abs(beside) < 0.3 || math.Signbit(beside) != math.Signbit(left)):
			return way{path: path, until: elapsed, latest: elapsed + lateTurn}
		case away && !reached && outbound < furthest && out >= base:
			flown.until, flown.latest, reached = elapsed, max(elapsed, flown.latest), true
		}
		if reached && out >= furthest {
			flown.latest = elapsed
			break
		}
	}
	return flown
}

// wayOn is the way an arrival flies a path this position has it on, for what it
// is being taken to.
func (m *Module) wayOn(ctx context.Context, state State, input contract.Input, path contract.Path, trueHeading float64) way {
	f, drawn := m.clearedFinal(ctx, state, input)
	if state.Vectoring != nil {
		f, _, drawn = m.vectoredApproach(ctx, input, *state.Vectoring)
	}
	if !drawn {
		return unplanned(path)
	}
	return f.untilDue(input.World.Ownship, path, trueHeading)
}

// wayAhead is the way this aircraft is already going: the arrival it is flying,
// or the heading it is on or still turning to. soon is as far as the next
// instruction is due, and late as far as it may be in coming: a level is raised
// for the first and lowered only over the second, or every report would change
// it as the ground came into reach.
func (m *Module) wayAhead(ctx context.Context, state State, input contract.Input) (soon, late []geo.Point) {
	ownship := input.World.Ownship
	if state.Vectoring == nil && state.Approach == nil {
		if arrival, flying := m.arrivalAhead(ctx, state, input); flying {
			return arrival, arrival
		}
	}
	along := m.wayOn(ctx, state, input, onTrack(ownship), ownship.HeadingDeg)
	if heading := flownHeading(state, input); heading != ownship.HeadingDeg {
		along = m.wayOn(ctx, state, input, ownship.Vectored(heading), heading)
	}
	return along.points(), along.path.For(along.latest)
}

// arrivalAhead is what is left of the arrival this aircraft is flying.
func (m *Module) arrivalAhead(ctx context.Context, state State, input contract.Input) ([]geo.Point, bool) {
	field, issue := m.field(ctx, input)
	if m.fixes == nil || issue != "" {
		return nil, false
	}
	arrival, filed := m.arrivalFor(ctx, input, field, handedArrival(state, field.ICAO))
	if !filed {
		return nil, false
	}
	runway := state.Runway
	if runway == "" {
		runway, _ = m.runwayInUse(ctx, input)
	}
	for _, entry := range append([]string{""}, arrival.Transitions...) {
		points, nearest, flying := m.alongArrival(ctx, input.World.Ownship, field, arrival.Path(runway, entry))
		if !flying {
			continue
		}
		from := input.World.Ownship.Position()
		way := []geo.Point{from}
		for _, point := range points[nearest+1:] {
			to := geo.At(point.latitude, point.longitude)
			way, from = append(way, straight(from, to)...), to
		}
		return way, true
	}
	return nil, false
}

// straight is the way from one place to another, the first left out.
func straight(from, to geo.Point) []geo.Point {
	var way []geo.Point
	miles, bearing := from.DistanceNM(to), from.BearingTo(to)
	for flown := arrivalSampleNM; flown < miles; flown += arrivalSampleNM {
		way = append(way, from.Ahead(bearing, flown, time.Hour))
	}
	return append(way, to)
}

// lowestOver is the lowest altitude above the sea the ground allows all along a
// way, or zero where nothing says.
//
// The grid is one number for a whole degree square, so it never overrides a
// sector altitude published for the very place, and it is ignored inside every
// circle one is drawn for. Outside them all it is the only thing there is.
//
// Where the sector altitudes are for mountains it is the sector altitude too, or
// the ground measured under it (lowestInMountains).
func (m *Module) lowestOver(ctx context.Context, input contract.Input, points []geo.Point) int {
	if m.terrain == nil {
		return 0
	}
	needed := m.lowestPublished(ctx, input, points)
	if m.belowSectors(ctx, input) {
		return m.lowestInMountains(ctx, input, points, needed)
	}
	return needed
}

// lowestPublished is lowestOver without the sector altitudes.
func (m *Module) lowestPublished(ctx context.Context, input contract.Input, points []geo.Point) int {
	field := m.airportFor(ctx, input)
	var inside, outside []geo.Point
	for _, point := range points {
		if _, published := field.SafeAltitudeAt(point.LatitudeDeg, point.LongitudeDeg); published {
			inside = append(inside, point)
		} else {
			outside = append(outside, point)
		}
	}
	needed, _ := m.groundMinimum(ctx, input, outside)
	return max(needed, m.lowestOnMesh(ctx, input, inside))
}

// lowestMeasured is lowestOver from the simulator's own ground alone, for a way
// something is published for: a sector altitude, or the approach.
func (m *Module) lowestMeasured(ctx context.Context, input contract.Input, points []geo.Point) int {
	needed := m.lowestOnMesh(ctx, input, points)
	if m.belowSectors(ctx, input) {
		return m.lowestInMountains(ctx, input, points, needed)
	}
	return needed
}

// lowestOnMesh is the ground's own minimum along a way, the grid's left out.
func (m *Module) lowestOnMesh(ctx context.Context, input contract.Input, points []geo.Point) int {
	needed, basis := m.groundMinimum(ctx, input, points)
	if basis != contract.TerrainGrid {
		return needed
	}
	// The grid answered for one of them, and the mesh may have for the rest.
	needed = 0
	for _, point := range points {
		if feet, basis := m.groundMinimum(ctx, input, []geo.Point{point}); basis == contract.TerrainMesh {
			needed = max(needed, feet)
		}
	}
	return needed
}

// Below the published sector altitude (A96).
//
// A sector altitude is one number for a slice of a twenty-five mile circle, and
// in mountains it is the number of the highest of them. Into Kelowna it holds an
// arrival at 9,700 feet down a valley whose ground allows 6,800, over a glidepath
// it cannot then come down onto. So at a field in mountains an arrival is kept
// over the ground along its way instead, which is what a minimum vectoring
// altitude is drawn from (FAA Order 8260.3G 11-3; ICAO Doc 8168 II-2-6).
//
// Only where this position is what points the aircraft. One flying its arrival
// has the altitudes that publishes, and going below them cancels them: into
// Salzburg on NUBR3R that put it at 4,000 feet over a mountain of 3,600, two
// miles short of the fix the arrival holds it at 5,000 to.
//
// Never anywhere else. At a flat field the ground allows a thousand feet less
// than the sector does, and the masts that the sector was drawn over are not in
// the simulator's mesh (docs/architecture/terrain.md, Decision 3). The same masts
// stand on the plain beside a mountain, so here all of the ground counts as
// mountainous and is kept 2,000 feet under. And it only ever lowers: no higher
// than the sector altitude, unless the ground itself asks for that, as before.

// sectorNM is how far round the field is looked at for mountains: the circle
// the sector altitudes are drawn for.
const sectorNM = 25.0

// belowSectors reports a field whose sector altitudes are for mountains the
// simulator's own ground shows.
func (m *Module) belowSectors(ctx context.Context, input contract.Input) bool {
	field := m.airportFor(ctx, input)
	fieldPosition := field.Position()
	if m.terrain == nil || len(field.SafeAltitudes) == 0 || !fieldPosition.Usable() {
		return false
	}
	highest, err := m.terrain.Minimum(ctx, contract.TerrainQuery{
		Path: []geo.Point{field.Position()}, Country: input.Station.Country, WithinNM: sectorNM,
	})
	return err == nil && highest.Basis == contract.TerrainMesh && highest.Mountainous
}

// lowestInMountains is the lowest altitude along a way at such a field: never
// under needed, which is what the ground there asks for itself, and as far under
// the sector altitude as ground that is all mountainous allows. Where the mesh
// does not say, the sector altitude stands.
func (m *Module) lowestInMountains(ctx context.Context, input contract.Input, points []geo.Point, needed int) int {
	field := m.airportFor(ctx, input)
	for _, point := range points {
		sector, _ := field.SafeAltitudeAt(point.LatitudeDeg, point.LongitudeDeg)
		floor := roundUpHundred(sector)
		if floor <= needed {
			continue
		}
		lowest, err := m.terrain.Minimum(ctx, contract.TerrainQuery{
			Path: []geo.Point{point}, Country: input.Station.Country, Radar: field.Position(), AllMountainous: true,
		})
		if err == nil && lowest.Basis == contract.TerrainMesh {
			floor = min(floor, roundUpHundred(lowest.AltitudeFt))
		}
		needed = max(needed, floor)
	}
	return needed
}

// onPublishedArrival reports an aircraft still flying its arrival, whose
// altitudes are published, and not a heading of this position's.
func (m *Module) onPublishedArrival(ctx context.Context, state State, input contract.Input) bool {
	if state.Vectoring != nil || state.Approach != nil {
		return false
	}
	_, flying := m.arrivalAhead(ctx, state, input)
	return flying
}

// lowestAhead is lowestOver for the way the aircraft is already going
// (wayAhead).
func (m *Module) lowestAhead(ctx context.Context, state State, input contract.Input, points []geo.Point) int {
	if m.terrain != nil && m.onPublishedArrival(ctx, state, input) {
		return m.lowestPublished(ctx, input, points)
	}
	return m.lowestOver(ctx, input, points)
}

// lowestToJoin is the lowest altitude for the rest of the way to final at a
// field in mountains, past the heading the aircraft is on: the base it will be
// turned onto, and for one not yet on vectors the way to it. Into Kelowna an
// arrival brought down to 8,100 feet on its downwind had to be climbed to 8,700
// for its base.
func (m *Module) lowestToJoin(ctx context.Context, state State, input contract.Input) int {
	if state.Approach != nil || state.Emergency != nil || !m.belowSectors(ctx, input) || m.onPublishedArrival(ctx, state, input) {
		return 0
	}
	if state.Vectoring != nil {
		if f, _, drawn := m.vectoredApproach(ctx, input, *state.Vectoring); drawn && !state.Vectoring.Base {
			return m.lowestOnBase(ctx, input, f)
		}
		return 0
	}
	f, drawn := m.expectedFinal(ctx, state, input)
	if !drawn || f.converging(input.World.Ownship) {
		return 0
	}
	toBase := straight(input.World.Ownship.Position(), f.baseFrom(input.World.Ownship))
	return max(m.lowestOver(ctx, input, toBase), m.lowestOnBase(ctx, input, f))
}

// lowestFurtherOn is the lowest altitude a heading at a field in mountains is
// given down to: for as long as it may be flown, and for the base after it. What
// it needs only until the next instruction is due is overVector's. Sent down to
// that, an arrival into Eagle was climbed again within a minute, and one into
// Innsbruck that could not be turned onto final was 600 feet under what lay past
// it (A96).
func (m *Module) lowestFurtherOn(ctx context.Context, input contract.Input, f final, trueHeading float64, onBase bool) int {
	if !f.measured {
		return 0
	}
	ownship := input.World.Ownship
	along := f.untilDue(ownship, ownship.Vectored(trueHeading), trueHeading)
	needed := m.lowestOver(ctx, input, along.path.For(along.latest))
	if !onBase {
		needed = max(needed, m.lowestOnBase(ctx, input.OnHeading(trueHeading), f))
	}
	return needed
}

// raisedFurther is a level that has to be said with a heading for the ground
// (overGround.levelFt), raised to needFt, which is for all of it, where the traffic
// allows: once for the whole, as keepClear does it, and not again further on.
func (m *Module) raisedFurther(ctx context.Context, input contract.Input, trueHeading float64, levelFt, needFt int) int {
	if levelFt == 0 || m.clears(ctx, input, levelFt, needFt) {
		return levelFt
	}
	whole, exact := m.clearLevelOver(ctx, input.OnHeading(trueHeading), m.raisedOver(ctx, input, levelFt, needFt), needFt)
	if !exact {
		return levelFt
	}
	return whole
}

// baseFrom is where the aircraft's downwind turns base.
func (f *final) baseFrom(ownship contract.AircraftState) geo.Point {
	outbound, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	return f.at(max(f.gate(ownship), outbound), math.Copysign(f.downwindOffset(ownship), left))
}

// lowestOnBase is the lowest altitude for a base still to be flown, from the end
// of the downwind to where final is joined. Nothing for an aircraft that is
// already on its way in, or anywhere but at a field in mountains. One being
// turned onto its downwind is asked about on the heading it is given (onHeading):
// into Eagle the base was left out, for an aircraft still pointing at final, and
// the 14,000 feet it was sent down to had to be 15,600 two minutes later (A96).
// And it is asked about from as far as pastBaseNM further out, because a base
// waits for traffic, height and ground, and an extension is further out still.
func (m *Module) lowestOnBase(ctx context.Context, input contract.Input, f final) int {
	ownship := input.World.Ownship
	if !f.measured || f.converging(ownship) {
		return 0
	}
	first, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	first = max(f.gate(ownship), first)
	beside := math.Copysign(f.downwindOffset(ownship), left)
	var bases []geo.Point
	for outbound := first; outbound <= first+pastBaseNM; outbound++ {
		from := f.at(outbound, beside)
		join := f.at(outbound-joinLateralNM/math.Tan(interceptAngleDeg*math.Pi/180), 0)
		bases = append(append(bases, from), straight(from, join)...)
	}
	return m.lowestOver(ctx, input, bases)
}

// groundMinimum asks under this position's own state's rules, from its own
// airport's radar.
func (m *Module) groundMinimum(ctx context.Context, input contract.Input, points []geo.Point) (int, contract.TerrainBasis) {
	if m.terrain == nil || len(points) == 0 || !points[0].Usable() {
		return 0, contract.TerrainUnknown
	}
	airport := m.airportFor(ctx, input)
	lowest, err := m.terrain.Minimum(ctx, contract.TerrainQuery{
		Path: points, Country: input.Station.Country, Radar: airport.Position(),
	})
	if err != nil || !lowest.Known() {
		return 0, contract.TerrainUnknown
	}
	return roundUpHundred(lowest.AltitudeFt), lowest.Basis
}

// raisedOver is a level given to this aircraft, raised where it has to be to
// clear a minimum above the sea. A flight level is nearer the ground than it
// reads on a day of low pressure (AircraftState.AboveSeaFt), and is raised by
// what that takes off it.
func (m *Module) raisedOver(ctx context.Context, input contract.Input, levelFt, minimumFt int) int {
	level := max(levelFt, minimumFt)
	if minimumFt <= 0 {
		return level
	}
	if airport := m.airportFor(ctx, input); !airport.FlightLevel(float64(level)) {
		return level
	}
	short := float64(minimumFt) - input.World.Ownship.AboveSeaFt(float64(level), true)
	if short <= 0 {
		return level
	}
	return roundUpHundred(level + int(math.Ceil(short)))
}

// clears reports a level that keeps this aircraft at or above a minimum above
// the sea.
func (m *Module) clears(ctx context.Context, input contract.Input, levelFt, minimumFt int) bool {
	return m.raisedOver(ctx, input, levelFt, minimumFt) == levelFt
}

// clearLevelOver is clearLevel for a level a minimum has a say in: none where
// the nearest separated one does not clear it.
func (m *Module) clearLevelOver(ctx context.Context, input contract.Input, wantedFt, minimumFt int) (int, bool) {
	level, exact := m.clearLevel(ctx, input, wantedFt)
	if !m.clears(ctx, input, level, minimumFt) {
		return 0, false
	}
	return level, exact
}

// overGround is what the ground makes of a heading.
type overGround struct {
	// needFt is the lowest altitude above the sea all along it, zero where
	// nothing says: what an aircraft has to be at. A level to give it is
	// raisedOver this.
	needFt int
	// levelFt is the level that has to be said with it, zero where the one the
	// aircraft is going to is enough.
	levelFt int
	// below is an aircraft under needFt, which has to climb for the heading.
	below bool
	// refused is a heading not to be given at all.
	refused bool
}

// asIs is a heading the aircraft can be given without a climb.
func (o *overGround) asIs() bool { return !o.refused && !o.below }

// over looks at a heading along the way it will be flown, for an aircraft going
// to a level; a level of zero is one nobody knows.
func (m *Module) over(ctx context.Context, input contract.Input, along way, trueHeading float64, toFt int) overGround {
	ownship := input.World.Ownship
	seen := overGround{needFt: m.lowestOver(ctx, input, along.points())}
	if seen.needFt == 0 {
		return seen
	}
	seen.below = ownship.AltitudeFtMSL < float64(seen.needFt-100)
	if seen.below && !m.climbsOver(ctx, input, along, seen.needFt) {
		seen.refused = true
		return seen
	}
	if (toFt == 0 && !seen.below) || (toFt != 0 && m.clears(ctx, input, toFt, seen.needFt)) {
		return seen
	}
	turned := input.OnHeading(trueHeading)
	needed := m.raisedOver(ctx, input, 0, seen.needFt)
	if seen.below {
		// The climb is for the ground, so it is all of it or none.
		_, lost := m.conflict(ctx, turned, needed)
		seen.levelFt, seen.refused = needed, lost
		return seen
	}
	seen.levelFt, _ = m.clearLevelOver(ctx, turned, needed, seen.needFt)
	seen.refused = seen.levelFt == 0
	return seen
}

// overVector is over for a heading to a final.
func (m *Module) overVector(ctx context.Context, state State, input contract.Input, f final, trueHeading float64) overGround {
	ownship := input.World.Ownship
	return m.over(ctx, input, f.untilDue(ownship, ownship.Vectored(trueHeading), trueHeading), trueHeading, m.goingTo(ctx, state, input))
}

// goingTo is the level the aircraft is flying to: the one this position gave,
// or the one standing for it on the shared board. Zero where nobody knows.
func (m *Module) goingTo(ctx context.Context, state State, input contract.Input) int {
	if level, known := assignedLevel(state); known {
		return level
	}
	return int(m.assignedLevel(ctx, input))
}

// climbsOver reports whether a climb to needFt clears the ground all along a
// way, at the 200 feet a mile every instrument climb is held to (AIM 5-2-9).
//
// An aircraft above the minimum where it is stays above every one it comes to.
// One already below it, on a missed approach, has only the clearance it has
// now, so it has to climb at least as fast as the ground rises (FAA JO 7110.65
// 5-6-3), and the ground that raises a minimum is still terrainLeadNM ahead
// when it first does.
func (m *Module) climbsOver(ctx context.Context, input contract.Input, along way, needFt int) bool {
	ownship := input.World.Ownship
	if ownship.GroundspeedKts <= 0 {
		return true
	}
	here := m.lowestOver(ctx, input, []geo.Point{ownship.Position()})
	low := ownship.AltitudeFtMSL < float64(here-100)
	lead := time.Duration(terrainLeadNM / ownship.GroundspeedKts * float64(time.Hour))
	for elapsed := time.Duration(0); elapsed <= along.until; elapsed += groundSample {
		needed := m.lowestOver(ctx, input, []geo.Point{along.path(elapsed)})
		if low {
			reached := ownship.ClimbedTo(float64(needFt), elapsed+lead)
			if needed > here && reached < float64(needed) && reached-ownship.AltitudeFtMSL < float64(needed-here) {
				return false
			}
			continue
		}
		if ownship.ClimbedTo(float64(needFt), elapsed) < float64(needed-100) {
			return false
		}
	}
	return true
}

// overJoin is a final with the ground where it is joined. An arrival is held on
// its vector until it is established (5-9-1), so where the minimum there is
// above the altitude the approach is joined at, the join moves out to where the
// glidepath is at it. Where it catches up with the glidepath nowhere inside the
// intercept window, nobody is vectored to this final.
func (m *Module) overJoin(ctx context.Context, input contract.Input, f final) final {
	altitude := f.interceptFt
	for {
		out := f.earliestJoinAt(altitude)
		if out > interceptMaxNM {
			f.joinGroundFt, f.walledIn = 0, altitude > f.interceptFt
			return f
		}
		raised := m.raisedOver(ctx, input, altitude, m.lowestMeasured(ctx, input, []geo.Point{f.at(out, 0)}))
		if raised <= altitude {
			return f
		}
		f.joinGroundFt, altitude = raised, raised
	}
}

// groundAllowsTurnOn reports a turn onto final the ground does not stop. A turn
// that clears the visual says no altitude to hold, and is the pilot's to keep
// clear.
func (m *Module) groundAllowsTurnOn(ctx context.Context, state State, input contract.Input, f final, runway string) bool {
	if m.terrain == nil || m.visualOnTurn(ctx, state, input, runway) {
		return true
	}
	_, interceptOverClear := m.interceptOver(ctx, input, f)
	return interceptOverClear
}

// interceptOver is the altitude held on the turn onto final from here until the
// aircraft is established, and whether the ground lets the turn be given: not
// where the climb does not clear it, nor where holding above it meets the
// course over the glidepath (5-9-1).
func (m *Module) interceptOver(ctx context.Context, input contract.Input, f final) (maintainFt int, clear bool) {
	ownship := input.World.Ownship
	maintainFt = f.joinAltitude(ownship)
	heading := f.interceptHeading(ownship)
	along := f.untilDue(ownship, ownship.Vectored(heading), heading)
	needed := m.lowestMeasured(ctx, input, along.points())
	if needed == 0 {
		return maintainFt, true
	}
	if !m.clears(ctx, input, maintainFt, needed) {
		at := along.path(along.until)
		if joined, _ := f.position(at.LatitudeDeg, at.LongitudeDeg); float64(needed) > f.glidepathFt(joined)+aboveGlidepathFt {
			return maintainFt, false
		}
		maintainFt = m.raisedOver(ctx, input, maintainFt, needed)
	}
	return maintainFt, ownship.AltitudeFtMSL >= float64(needed-100) || m.climbsOver(ctx, input, along, needed)
}

// publishedInstead takes an arrival this position has no heading for onto the
// approach the way it is published: direct to a fix it begins at (A47). The
// arrival that leads onto it is tried before any vector is (vectorToFinal).
func (m *Module) publishedInstead(ctx context.Context, rec *recorder, input contract.Input, f final,
	preface contract.Words) (contract.Outcome, bool, error) {
	if _, _, crowded := f.gapAhead(input); crowded || f.procedure.Ident == "" {
		return contract.Outcome{}, false, nil
	}
	join, joins := m.directToFix(ctx, input, f, f.procedure, f.runway, "")
	if !joins {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.clearDirect(ctx, rec, input, f, join, f.procedure, f.runway, preface)
	return outcome, true, err
}

// waitsForGround reports a heading better not given yet: it needs a climb or is
// not to be given at all, and the way the aircraft is already going is clear.
func (m *Module) waitsForGround(ctx context.Context, state State, input contract.Input, f final, trueHeading float64) bool {
	if m.terrain == nil {
		return false
	}
	if over := m.overVector(ctx, state, input, f, trueHeading); over.asIs() {
		return false
	}
	return m.staysClear(ctx, state, input)
}

// baseWaitsForGround is waitsForGround for a base, which the downwind can be
// carried on for: it waits until the base would be clear from a little before
// here too. A minimum is a step and no pilot turns to the second, and a base
// given at the edge of one is taken back half way round.
func (m *Module) baseWaitsForGround(ctx context.Context, state State, input contract.Input, f final, trueHeading float64) bool {
	if m.waitsForGround(ctx, state, input, f, trueHeading) {
		return true
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	before := ownshipPosition.Ahead(flownTrack(ownship)+180, turnsEarlyNM, time.Hour)
	ownship.LatitudeDeg, ownship.LongitudeDeg = before.LatitudeDeg, before.LongitudeDeg
	input.World.Ownship = ownship
	return m.waitsForGround(ctx, state, input, f, trueHeading)
}

// staysClear reports an aircraft that needs no climb on the way it is already
// going: there is time to wait for a better heading than one that needs one.
func (m *Module) staysClear(ctx context.Context, state State, input contract.Input) bool {
	soon, _ := m.wayAhead(ctx, state, input)
	needed := m.lowestAhead(ctx, state, input, soon)
	going := m.goingTo(ctx, state, input)
	return input.World.Ownship.AltitudeFtMSL >= float64(needed-100) && (going == 0 || m.clears(ctx, input, going, needed))
}

// keepClear raises a level this position gave to what the ground ahead needs,
// where the aircraft has flown on past what was looked at when it was given:
// the next instruction has not come, or there was none to give. Not on the
// published missed approach.
func (m *Module) keepClear(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	assigned, known := assignedLevel(state)
	if m.terrain == nil || !known || state.OnMissed || state.Approach != nil || awaitingReadback(state) || m.keepsArrivalLevels(ctx, state, input) {
		return contract.Outcome{}, false, nil
	}
	soon, late := m.wayAhead(ctx, state, input)
	if m.clears(ctx, input, assigned, m.lowestAhead(ctx, state, input, soon)) {
		return contract.Outcome{}, false, nil
	}
	// As much of a climb as the traffic allows, whether or not it reaches the
	// minimum in time: any of it is higher than none.
	needed, _ := m.clearLevel(ctx, input, m.raisedOver(ctx, input, assigned, m.lowestAhead(ctx, state, input, late)))
	if needed <= assigned {
		return contract.Outcome{}, false, nil
	}
	oweOverGround(rec, state, assigned, needed)
	outcome, err := m.issueOverGround(ctx, rec, state, input, needed, m.verbTo(ctx, input, needed))
	return outcome, true, err
}

// issueOverGround gives a level for the ground to an aircraft on a heading it
// keeps: the record keeps it too.
func (m *Module) issueOverGround(ctx context.Context, rec *recorder, state State, input contract.Input, level int, verb levelVerb) (contract.Outcome, error) {
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: level, At: input.Since()}
	if before := state.Assigned; before != nil {
		assignment.HeadingDeg, assignment.HeadingTrueDeg = before.HeadingDeg, before.HeadingTrueDeg
	}
	words := address(input.Flight.Callsign, then(assignWords(verb, level, m.airportFor(ctx, input)), "."))
	assignment.Phrase = contract.PhraseOf(words)
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, contract.CategoryInstruction, words,
		[]contract.Element{m.levelElement(ctx, input, level)}, readbacks.Arm(assignment.ID, input.Since()))
}

// keepsArrivalLevels reports an aircraft kept on the altitudes its arrival
// publishes, which are its minimum.
func (m *Module) keepsArrivalLevels(ctx context.Context, state State, input contract.Input) bool {
	if state.Vectoring != nil {
		return false
	}
	join, via := m.expectedConnection(ctx, state, input)
	return via && join.restricted != ""
}

// descentFloor is the lowest altitude above the sea a descent may be given to on
// the way the aircraft is going. Zero for one kept on the altitudes its arrival or its
// approach publishes.
func (m *Module) descentFloor(ctx context.Context, state State, input contract.Input) int {
	if m.terrain == nil {
		return 0
	}
	if state.sinceTerrainAlert(input.Since()) {
		// No lower than it is, or is climbing to (terrain_alert.go).
		return max(int(math.Ceil(input.World.Ownship.AltitudeFtMSL)), previousLevel(state))
	}
	if state.Approach != nil && m.onClearedFinal(ctx, state, input) {
		// On the approach it is cleared for, whose altitudes are published.
		return 0
	}
	if m.keepsArrivalLevels(ctx, state, input) {
		return 0
	}
	_, late := m.wayAhead(ctx, state, input)
	if m.onPublishedArrival(ctx, state, input) || !m.belowSectors(ctx, input) {
		return m.lowestAhead(ctx, state, input, late)
	}
	if state.Assigned != nil && state.Assigned.Orbit && input.Since().Sub(state.Assigned.At) < orbitWindow+turningWindow {
		// Where it points now says nothing about where it is going next, and
		// the last of the circle is flown after the window for it is over.
		return m.goingTo(ctx, state, input)
	}
	return max(m.lowestOver(ctx, input, late), m.lowestToJoin(ctx, state, input)) + betweenSamplesFt
}

// oweOverGround records the level the ground keeps an aircraft from, to be given
// once it is past (owedLevel). A level owed already stands.
func oweOverGround(rec *recorder, state State, wantedFt, givenFt int) {
	if wantedFt <= 0 || givenFt <= wantedFt || state.WantedFt != 0 {
		return
	}
	rec.Add(eventLevelOwed, levelOwed{AltitudeFt: wantedFt, Ground: true})
}

// verbTo is what a level asks of the aircraft from where it is, read the way
// the level is said.
func (m *Module) verbTo(ctx context.Context, input contract.Input, feet int) levelVerb {
	airport := m.airportFor(ctx, input)
	flightLevel := airport.FlightLevel(float64(feet))
	switch above := input.World.Ownship.ReadoutFt(flightLevel) - float64(feet); {
	case above > maintainWithinFt:
		return verbDescend
	case above < -maintainWithinFt:
		return verbClimb
	}
	return verbMaintain
}
