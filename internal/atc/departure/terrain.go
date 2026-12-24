package departure

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The ground under a heading, a direct and a level.
//
// While an IFR aircraft flies a heading it was given, or a direct that takes it
// off its route, the controller keeps it clear of the ground (ICAO Doc 4444
// 8.6.5.2). Every heading this position gave was checked against traffic and
// none against the ground (docs/architecture/terrain.md).
//
// A departure is the one aircraft that cannot simply be held to a minimum. It
// starts below all of them, and FAA JO 7110.65 5-6-3 lets a terminal position
// vector it there where the climb clears the obstacles on the way, or where
// none is prominent within ten miles and the climb to the minimum is not
// interrupted. Nothing here knows an obstacle from a hill, so this console
// reads that rule this way: a turn is refused where the aircraft would be below
// the minimum of a point on it, and that minimum is higher than the one where
// it is now. Over flat ground nothing is higher than here and nothing changes.
// Ground rising ahead is what 5-6-3 is about. The climb is taken at the 200
// feet a mile every instrument departure is held to (AIM 5-2-9).
//
// The level is the other half. A heading that levels off under the ground ahead
// interrupts the climb 5-6-3 asks for, so it is given with a higher level where
// this position has one, and otherwise not at all: the aircraft stays on its
// published procedure and the next position report looks again. Nothing is said
// about a turn nobody asked for.
//
// On a heading already being flown, a climb is never refused for stopping short
// of the minimum ahead, because refusing it leaves the aircraft lower. The
// minimum ahead binds what would take it lower than it has: a descent, and a
// level under the one it is assigned, for traffic as for anything else.
//
// The ground is measured from the sea and a flight level is not, so every level
// is compared with it as aboveSea.
//
// The published route and procedure are never checked, because their own
// altitudes are the minimum. 5-6-1 also keeps an aircraft on an obstacle
// departure procedure until it is at or above the minimum. Nothing here says
// which procedures are those, so that rule is not applied.
//
// Without a terrain source, or where it has no answer, this position decides
// what it decided before there was one.

// directLookNM is how far along a direct the ground is looked at. It is the
// forty miles of the antenna 5-5-4 gives a terminal position, and the aircraft
// is the next controller's by the end of it.
const directLookNM = 40.0

// directTurnAllowed bounds the time a direct's own turn can add to it: longer
// than the slowest reversal takes.
const directTurnAllowed = 5 * time.Minute

// ground is the terrain port, asked as this position asks it: under its own
// state's distances and heights, from its own airport's radar.
type ground struct {
	terrain contract.Terrain
	country string
	radar   geo.Point
}

func (m *Module) ground(ctx context.Context, input contract.Input) ground {
	asked := ground{terrain: m.terrain, country: input.Station.Country}
	if m.terrain == nil {
		return asked
	}
	if field, issue := m.field(ctx, input); issue == "" {
		if at := field.Position(); at.Usable() {
			asked.radar = at
		}
	}
	return asked
}

// minimum is the lowest altitude for a whole path, where anything knows one.
func (g *ground) minimum(ctx context.Context, path ...geo.Point) (int, bool) {
	if g.terrain == nil || len(path) == 0 || !path[0].Usable() {
		return 0, false
	}
	lowest, err := g.terrain.Minimum(ctx, contract.TerrainQuery{Path: path, Country: g.country, Radar: g.radar})
	if err != nil || !lowest.Known() {
		return 0, false
	}
	return lowest.AltitudeFt, true
}

// way is where an aircraft will be, and for how long that is this position's
// doing.
type way struct {
	path    contract.Path
	horizon time.Duration
}

// wayAlong is the way a vector will be flown: round the turn and along the
// heading, or round to a direct's fix and as far along it as this position
// looks. A vector here ends when it has been read back and the direct after it
// can be given, so nothing planned ends it and it is looked at for the whole of
// UnplannedVector.
func (m *Module) wayAlong(ctx context.Context, input contract.Input, vector Vector) (way, bool) {
	heading, known := m.flownHeading(ctx, input, vector)
	if !known {
		return way{}, false
	}
	if vector.Direct {
		if fix, found := m.fix(ctx, input, vector.Toward); found {
			return directTo(input.World.Ownship, fix.Position()), true
		}
	}
	return way{path: input.World.Ownship.Vectored(heading), horizon: contract.UnplannedVector}, true
}

// directTo is the way to a place on the aircraft's own navigation, until it has
// covered the distance there or directLookNM of it. The turn is part of that: an
// aircraft sent back the way it came spends a minute and a half getting no
// nearer, and measured by distance alone the way ended before the ground did.
func directTo(ownship contract.AircraftState, to geo.Point) way {
	from := ownship.Position()
	course := from.BearingTo(to)
	direct := way{path: ownship.Vectored(course), horizon: contract.UnplannedVector}
	if ownship.GroundspeedKts <= 0 {
		return direct
	}
	wantedNM := min(from.DistanceNM(to), directLookNM)
	straight := time.Duration(wantedNM / ownship.GroundspeedKts * float64(time.Hour))
	covered := func(elapsed time.Duration) float64 {
		east, north := from.OffsetMeters(direct.path(elapsed))
		radians := course * math.Pi / 180
		return (east*math.Sin(radians) + north*math.Cos(radians)) / metersPerNauticalMile
	}
	for direct.horizon = straight; direct.horizon < straight+directTurnAllowed && covered(direct.horizon) < wantedNM; {
		direct.horizon += sampleEvery
	}
	return direct
}

// climbsClear reports whether an aircraft climbing to a height above the sea
// along a way is never below a minimum higher than the one where it is now.
// needed is the minimum of the whole way.
func (g *ground) climbsClear(ctx context.Context, ownship contract.AircraftState, along way, needed, heightFt int) bool {
	if ownship.AltitudeFtMSL >= float64(needed) {
		return true
	}
	here, known := g.minimum(ctx, ownship.Position())
	if !known || needed <= here {
		return true
	}
	for elapsed := time.Duration(0); ; elapsed = min(elapsed+sampleEvery, along.horizon) {
		reached := ownship.ClimbedTo(float64(heightFt), elapsed)
		if reached >= float64(needed) {
			// Above all of it from here on.
			return true
		}
		if lowest, known := g.minimum(ctx, along.path(elapsed)); known && lowest > here && reached < float64(lowest) {
			return false
		}
		if elapsed >= along.horizon {
			return true
		}
	}
}

// aboveSea is how high above the sea this aircraft will be at a level, which is
// what the ground is measured in. A level said as a flight level is nearer the
// ground than it reads on a day of low pressure.
func (m *Module) aboveSea(ctx context.Context, input contract.Input, levelFt int) int {
	field, _ := m.field(ctx, input)
	return int(input.World.Ownship.AboveSeaFt(float64(levelFt), field.FlightLevel(float64(levelFt))))
}

// turnClears reports whether a vector may be given as it is to an aircraft
// going to a level. A level of zero is one nobody knows, and the aircraft is
// taken to stay where it is.
func (m *Module) turnClears(ctx context.Context, input contract.Input, vector Vector, levelFt int) bool {
	return m.turnClearsAt(ctx, input, vector, m.aboveSea(ctx, input, levelFt))
}

// turnClearsAt is turnClears for a height above the sea.
func (m *Module) turnClearsAt(ctx context.Context, input contract.Input, vector Vector, heightFt int) bool {
	along, known := m.wayAlong(ctx, input, vector)
	if !known {
		return true
	}
	asked := m.ground(ctx, input)
	needed, known := asked.minimum(ctx, along.path.For(along.horizon)...)
	if !known {
		return true
	}
	if heightFt > 0 && heightFt < needed {
		return false
	}
	return asked.climbsClear(ctx, input.World.Ownship, along, needed, heightFt)
}

// overGround is what the ground leaves of a vector: the vector as it is, the
// vector with a climb to climbTo, or none.
func (m *Module) overGround(ctx context.Context, state State, input contract.Input, vector Vector, levelFt int) (climbTo int, clear bool) {
	if m.turnClears(ctx, input, vector, levelFt) {
		return 0, true
	}
	climbTo = m.levelOverGround(ctx, state, input, vector, levelFt)
	return climbTo, climbTo > 0
}

// levelOverGround is the lowest level that makes a vector clear of the ground
// and that this position may give: in its own sky, no higher than the flight is
// going, and separated along the turn (FAA JO 7110.65 5-5-4, 4-5-1). Zero where
// there is none, and for an aircraft whose level is already being decided: one
// owed a level, in an open encounter, or in an emergency.
func (m *Module) levelOverGround(ctx context.Context, state State, input contract.Input, vector Vector, levelFt int) int {
	if m.airspace == nil || state.WantedFt != 0 || len(state.AlertedTracks) > 0 || state.Emergency != nil {
		return 0
	}
	needed := m.lowestAlong(ctx, input, vector)
	if m.aboveSea(ctx, input, levelFt) >= needed || !m.turnClearsAt(ctx, input, vector, needed) {
		// The level is not what is wrong: the climb does not get there in time.
		return 0
	}
	going := m.goingTo(ctx, state, input)
	above := math.Max(float64(needed), input.World.Ownship.AltitudeFtMSL)
	level := int(math.Ceil(above/levelStepFt)) * levelStepFt
	for probe := 0; probe < maxCeilingProbes && level <= going; probe++ {
		if m.aboveSea(ctx, input, level) >= needed && m.worksThisLevel(ctx, input, level) {
			if _, lost := m.conflict(ctx, m.alongTurn(ctx, input, vector), level); !lost {
				return level
			}
		}
		level += levelStepFt
	}
	return 0
}

// lowestAlong is the lowest level for an aircraft flying a vector, or zero
// where nothing knows one.
func (m *Module) lowestAlong(ctx context.Context, input contract.Input, vector Vector) int {
	along, known := m.wayAlong(ctx, input, vector)
	if !known {
		return 0
	}
	ground := m.ground(ctx, input)
	needed, _ := ground.minimum(ctx, along.path.For(along.horizon)...)
	return needed
}

// lowestLevel is the lowest this position may assign on the way the aircraft is
// flying now, above the sea, or zero where nothing knows one.
//
// That is the minimum ahead, or what the aircraft has already where that is
// lower, so a climb is never refused. On a heading or a direct of this
// position's it has the level it is assigned, and stopping it under that is
// taking it lower. On its own route the published altitudes answer for where a
// climb stops, and it has only the altitude it is at.
func (m *Module) lowestLevel(ctx context.Context, state State, input contract.Input) int {
	ownship := input.World.Ownship
	if vector, on := m.steering(ctx, state, input); on {
		return min(m.lowestAlong(ctx, input, vector), max(m.aboveSea(ctx, input, assignedAltitude(state)), int(ownship.AltitudeFtMSL)))
	}
	ground := m.ground(ctx, input)
	needed, known := ground.minimum(ctx, ownship.Straight().For(contract.UnplannedVector)...)
	if !known {
		return 0
	}
	return min(needed, int(ownship.AltitudeFtMSL))
}

// steering is the heading or direct of this position's the aircraft is flying.
// A direct is over once its fix is behind: the aircraft is on its route again.
func (m *Module) steering(ctx context.Context, state State, input contract.Input) (Vector, bool) {
	if state.Vector == nil || diverting(state) {
		return Vector{}, false
	}
	vector := *state.Vector
	if !vector.Direct {
		return vector, true
	}
	if !strings.EqualFold(m.aheadOnRoute(ctx, input, vector.Toward), vector.Toward) {
		return Vector{}, false
	}
	ownship := input.World.Ownship
	fix, found := m.fix(ctx, input, vector.Toward)
	ownshipPosition := ownship.Position()
	if !found || (vector.ReadBack && math.Cos((ownshipPosition.BearingTo(fix.Position())-ownship.HeadingDeg)*math.Pi/180) < 0) {
		return Vector{}, false
	}
	return vector, true
}

// landingDirectClears reports whether an aircraft in an emergency can be
// cleared straight to a field. Only ground rising above its climb counts: how
// high it will get is not known, and it is told where the field is either way.
func (m *Module) landingDirectClears(ctx context.Context, state State, input contract.Input, field contract.Airport) bool {
	ownship := input.World.Ownship
	along, asked := directTo(ownship, field.Position()), m.ground(ctx, input)
	needed, known := asked.minimum(ctx, along.path.For(along.horizon)...)
	return !known || asked.climbsClear(ctx, ownship, along, needed, m.aboveSea(ctx, input, assignedAltitude(state)))
}

// vectorHeld is a turn the aircraft is owed that the ground ahead kept back.
type vectorHeld struct {
	HeadingDeg int    `json:"headingDeg,omitempty"`
	Toward     string `json:"toward,omitempty"`
}

// holdVector records a turn kept back, once.
func holdVector(rec *recorder, state *State, turn Vector) {
	if state.VectorHeld {
		return
	}
	state.VectorHeld = true
	rec.Add(eventVectorHeld, vectorHeld{HeadingDeg: turn.HeadingDeg, Toward: turn.Toward})
}

// heldVector gives a turn the ground kept back, once the aircraft is high
// enough for it, without the pilot asking.
func (m *Module) heldVector(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !state.VectorHeld || ownReadbackPending(state, input) {
		return contract.Outcome{}, false, nil
	}
	turn, owed := m.onVectors(ctx, state, input)
	if !owed || !strings.EqualFold(m.aheadOnRoute(ctx, input, turn.Toward), turn.Toward) {
		// Past the fix it was for, the aircraft has found its own way onto its
		// route.
		return contract.Outcome{}, false, nil
	}
	if !m.turnHolds(ctx, state, input, turn) {
		return contract.Outcome{}, false, nil
	}
	climbTo, safe := m.overGround(ctx, state, input, turn, assignedAltitude(state))
	if !safe {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.issueTurn(ctx, rec, input, turn, climbTo)
	return outcome, true, err
}

// issueTurn gives a vector, with the climb it needs where it needs one.
func (m *Module) issueTurn(ctx context.Context, rec *recorder, input contract.Input, turn Vector, climbTo int) (contract.Outcome, error) {
	if climbTo > 0 {
		return m.issueClimbingTurn(ctx, rec, input, turn, climbTo, nil)
	}
	rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
	return rec.instruct(input, contract.CategoryInstruction, turn.Words(), turn.elements(),
		readbacks.Arm(turn.ID, input.Since()))
}

// issueClimbingTurn gives a climb and a vector in one transmission with one
// readback, after the identification where this is the check-in's answer.
func (m *Module) issueClimbingTurn(ctx context.Context, rec *recorder, input contract.Input, turn Vector, climbTo int, identified contract.Words) (contract.Outcome, error) {
	words, elements := m.recordClimbingTurn(ctx, rec, input, turn, climbTo)
	if identified != nil {
		words, elements = together(input.Flight.Callsign, identified, words), contract.Identified(elements...)
	}
	return rec.instruct(input, contract.CategoryInstruction, words, elements, readbacks.Arm(input.TransmissionID(), input.Since()))
}

// recordClimbingTurn records a climb and a vector given in one transmission,
// and returns what is read back of it.
func (m *Module) recordClimbingTurn(ctx context.Context, rec *recorder, input contract.Input, turn Vector, climbTo int) (contract.Words, []contract.Element) {
	callsign := input.Flight.Callsign
	field, _ := m.field(ctx, input)
	alone := climbWords(callsign, climbTo, field)
	words := together(callsign, alone, turn.Words())
	own := contract.PhraseOf(alone)
	turn = turn.within(input.TransmissionID(), words)
	rec.Add(eventClimbIssued, climbIssued{Climb: Climb{
		ID: turn.ID, AltitudeFt: climbTo, Phrase: turn.Phrase, Own: own.Text, OwnSaid: own.Said, Issued: input.Since(),
	}})
	rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
	return words, append([]contract.Element{m.levelElement(ctx, input, climbTo)}, turn.elements()...)
}

// unableTurnTerrainWords refuses a turn because of the ground. It gives no
// heading to keep, unlike the refusal for traffic, because that heading would
// be this position's and nobody has looked along it.
func unableTurnTerrainWords(callsign string) contract.Words {
	return address(callsign, line("unable_turn_terrain"))
}

// unableTerrainWords refuses a level because of the ground.
func (m *Module) unableTerrainWords(ctx context.Context, input contract.Input, level int) contract.Words {
	field, _ := m.field(ctx, input)
	return address(input.Flight.Callsign, then(line("unable_due_terrain",
		"level", spokenAltitude(level, field.FlightLevel(float64(level)))), "."))
}
