package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A turn for traffic.
//
// Where no level keeps an arrival from a loss of separation less than a minute
// away, it is turned clear of it (FAA JO 7110.65 5-6-1): "traffic, two o'clock,
// six miles, four thousand, turn left heading one eight zero". It is given the way
// back to its final as soon as that is clear of the same traffic.
//
// One of a pair is turned and never both, on two positions that see each other's
// aircraft and nothing else of each other. The rule is read from the flight IDs and
// from who is flying down a final, which both can see (notTheOneToTurn).

const (
	// turnClearFor is how long the new heading has to keep the arrival clear of
	// everybody.
	turnClearFor = 150 * time.Second
	// turnAgainAfter is how long an arrival turned for traffic is not turned for any
	// again, and mostTurnsAway how often one is, so it is not turned round and round.
	turnAgainAfter = 3 * time.Minute
	mostTurnsAway  = 3
	// awayLeast and awayMost are how long it is kept from being turned back.
	awayLeast = 40 * time.Second
	awayMost  = 2 * time.Minute
	// backClearFor is how long the way back has to be clear of the traffic it was
	// turned for.
	backClearFor = time.Minute

	// downFinalNM and downFinalDeg are an aircraft plainly flying down a final. The
	// other of a pair is turned for it.
	downFinalNM  = 0.5
	downFinalDeg = 15.0
	// nearFinalNM and nearFinalDeg are an arrival on a final or about to be, which is
	// not turned off it. They are wider, and it is still not turned leftFinalFor
	// after it has left: another position may have taken it for one flying down the
	// final, and turned its own.
	nearFinalNM  = 1.5
	nearFinalDeg = 45.0
	leftFinalFor = 2 * time.Minute
	// clearOfFinalNM is how near a turn may bring an arrival to a final.
	clearOfFinalNM = 1.0
	// turnSample is how finely a turn is followed.
	turnSample = 5 * time.Second
)

// alongFinal is an arrival coming to a final, or leaving one.
type alongFinal struct {
	Along bool      `json:"along,omitempty"`
	At    time.Time `json:"at"`
}

// turnAway turns this arrival clear of traffic, as an ordinary instruction with the
// traffic it is for.
func (m *Module) turnAway(ctx context.Context, rec *recorder, state State, input contract.Input, other otherAircraft,
	found encounter, where relative) (contract.Outcome, bool, error) {

	f, heading, withheld := m.turnFor(ctx, state, input, other, found)
	if withheld.Reason != "" {
		rec.turns.because(other, found, withheld.Reason)
		rec.turns.pairs[len(rec.turns.pairs)-1].Headings = withheld.Headings
		return contract.Outcome{}, false, nil
	}
	rec.turns.done(other)
	rec.Add(eventSafetyAlert, safetyAlert{
		At: input.Since(), TrackID: other.Track.ID, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles, Kind: alertTurned,
	})
	rec.Add(eventVectorsAmended, vectorsAmended{Away: other.Track.ID, At: input.Since()})
	assignment := Assignment{ID: input.TransmissionID(), HeadingDeg: f.assignedHeading(heading), HeadingTrueDeg: heading, At: input.Since(),
		Turn: turnWord(input.World.Ownship.HeadingDeg, heading)}
	if state.Assigned != nil {
		assignment.AltitudeFt, assignment.LevelKept = state.Assigned.AltitudeFt, true
	}
	// The heading alone is read back.
	turn := headingClause(assignment.Turn, assignment.HeadingDeg)
	assignment.Phrase = contract.PhraseOf(address(input.Flight.Callsign, then(turn, ".")))
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	parts := append(trafficParts(where, other.Track), turn)
	outcome, err := rec.instruct(input, contract.CategoryInstruction, address(input.Flight.Callsign, then(joined(", ", parts...), ".")),
		m.assignmentElements(ctx, input, assignment, state.Assigned), readbacks.Arm(assignment.ID, input.Since()))
	return contract.Separating(outcome), true, err
}

// turnFor is the heading that turns this arrival clear of another, or why it is not
// turned.
func (m *Module) turnFor(ctx context.Context, state State, input contract.Input, other otherAircraft, found encounter) (final, float64, notTurned) {
	if found.After > imminentHorizon {
		return final{}, 0, notTurned{Reason: notTurnedLater}
	}
	if reason := mayNotTurnAway(state, input); reason != "" {
		return final{}, 0, notTurned{Reason: reason}
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *state.Vectoring)
	if !drawn {
		return final{}, 0, notTurned{Reason: notTurnedNoFinal}
	}
	if curvedFinal(f.procedure) {
		return final{}, 0, notTurned{Reason: notTurnedCurved}
	}
	if reason := m.notTheOneToTurn(ctx, input, f, other); reason != "" {
		return final{}, 0, notTurned{Reason: reason}
	}
	heading, shut, clear := m.headingClear(ctx, state, input, f, other)
	if !clear {
		return final{}, 0, notTurned{Reason: notTurnedNoHeading, Headings: &shut}
	}
	return f, heading, notTurned{}
}

// mayNotTurnAway is why this position cannot turn the arrival and bring it back, and
// empty for one on vectors, not cleared for its approach, that it can.
func mayNotTurnAway(state State, input contract.Input) string {
	now := input.Since()
	switch {
	case state.Approach != nil:
		return notTurnedCleared
	case state.Vectoring == nil || state.Vectoring.Ident == "":
		return notTurnedNoVectors
	case state.Emergency != nil:
		return notTurnedEmergency
	case state.MissedPending || state.OnMissed || state.BrokenOff:
		return notTurnedMissed
	case waitingToBeSaid(state, input):
		return notTurnedUnsaid
	case circling(state, input):
		return notTurnedCircling
	case state.AlongFinal:
		return notTurnedOnFinal
	case !state.LeftFinalAt.IsZero() && now.Sub(state.LeftFinalAt) < leftFinalFor:
		return notTurnedLeftFinal
	case state.TurnsAway >= mostTurnsAway:
		return notTurnedOften
	case !state.TurnedAt.IsZero() && now.Sub(state.TurnedAt) < turnAgainAfter:
		return notTurnedLately
	}
	return ""
}

// notTheOneToTurn is why of this arrival and another it is not this one that is
// turned. It is, and this is empty, where the other is flying down a final or cleared for
// its approach, because neither is turned (mayNotTurnAway). Otherwise it is the one with
// the higher flight ID, as in climbFromLevel. If the one to turn may not be, neither is.
//
// The other is one Approach works. A departure's controller has a rule of its own,
// and could turn it as well.
func (m *Module) notTheOneToTurn(ctx context.Context, input contract.Input, f final, other otherAircraft) string {
	if other.Track.FlightID == "" || m.levels == nil {
		return notTurnedNotApproachs
	}
	given, found, err := m.levels.Assigned(ctx, other.Track.FlightID)
	if err != nil || !found || given.Role != contract.RoleApproach {
		return notTurnedNotApproachs
	}
	if m.downFinal(ctx, input, f, trackState(other.Track), downFinalNM, downFinalDeg) || other.Track.FlightID < input.Flight.ID ||
		m.clearedForApproach(ctx, input, other.Track.FlightID) {
		return ""
	}
	return notTurnedTheirs
}

// downFinal reports an aircraft flying down this final or a parallel's, within
// besideNM and offDeg of it.
func (m *Module) downFinal(ctx context.Context, input contract.Input, f final, aircraft contract.AircraftState, besideNM, offDeg float64) bool {
	out, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	if out <= 0 || math.Abs(angleBetween(aircraft.HeadingDeg, f.trueCourse)) > offDeg {
		return false
	}
	for _, beside := range m.finalsBeside(ctx, input, f) {
		if math.Abs(left-beside) <= besideNM {
			return true
		}
	}
	return false
}

// finalsBeside is how far left of this final it and each of its parallels are.
func (m *Module) finalsBeside(ctx context.Context, input contract.Input, f final) []float64 {
	beside := []float64{0}
	if m.surfaces == nil {
		return beside
	}
	surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility)
	if err != nil || !found {
		return beside
	}
	for _, end := range parallelEnds(surface, f) {
		_, left := f.position(end.LatitudeDeg, end.LongitudeDeg)
		beside = append(beside, left)
	}
	return beside
}

// noteAlongFinal keeps on record whether an arrival is on a final or about to be, and
// when it left one, and hands the state back as it now is.
func (m *Module) noteAlongFinal(ctx context.Context, rec *recorder, state State, input contract.Input) State {
	f, drawn := m.boundFor(ctx, state, input)
	if !drawn {
		return state
	}
	along := m.downFinal(ctx, input, f, input.World.Ownship, nearFinalNM, nearFinalDeg)
	if along != state.AlongFinal {
		noted := alongFinal{Along: along, At: input.Since()}
		rec.Add(eventAlongFinal, noted)
		state.noteAlong(noted)
	}
	return state
}

func (s *State) noteAlong(noted alongFinal) {
	if s.AlongFinal && !noted.Along {
		s.LeftFinalAt = noted.At
	}
	s.AlongFinal = noted.Along
}

// headingClear is the smallest turn that keeps this arrival clear of everybody,
// tried away from the traffic first. It keeps off every final, so nobody is turned
// across a parallel, and is one the ground allows at the level the arrival has. Where
// there is none it says what shut them.
func (m *Module) headingClear(ctx context.Context, state State, input contract.Input, f final, other otherAircraft) (float64, headingsShut, bool) {
	ownship := input.World.Ownship
	position := ownship.Position()
	away := -1.0
	if angleBetween(position.BearingTo(other.Track.Position()), ownship.HeadingDeg) < 0 {
		away = 1
	}
	planned := m.foresee(ctx, state, input, ownship.HeadedFor(assignedLevel(state)))
	others, finals := m.others(ctx, input), m.finalsBeside(ctx, input, f)
	var shut headingsShut
	for _, by := range []float64{30, 45, 60, 90} {
		for _, side := range []float64{away, -away} {
			heading := math.Mod(ownship.HeadingDeg+side*by+360, 360)
			path := ownship.Vectored(heading)
			if f.comesToFinal(path, finals, turnClearFor) {
				shut.Final++
				continue
			}
			if !planned.clearOf(others, path, turnClearFor) {
				shut.Traffic++
				continue
			}
			if ground := m.overVector(ctx, state, input, f, heading); ground.asIs() && ground.levelFt == 0 {
				return heading, shut, true
			}
			shut.Ground++
		}
	}
	return 0, shut, false
}

// comesToFinal reports a path that inside the horizon crosses any of the finals beside this one, or
// comes within clearOfFinalNM of one. An aircraft nearer than that already may only
// fly away from it.
func (f *final) comesToFinal(path contract.Path, finals []float64, horizon time.Duration) bool {
	from := path(0)
	_, start := f.position(from.LatitudeDeg, from.LongitudeDeg)
	for elapsed := time.Duration(0); elapsed <= horizon; elapsed += turnSample {
		at := path(elapsed)
		out, left := f.position(at.LatitudeDeg, at.LongitudeDeg)
		for _, beside := range finals {
			least := math.Min(clearOfFinalNM, math.Abs(start-beside)-0.05)
			if out > 0 && (math.Abs(left-beside) < least || math.Signbit(left-beside) != math.Signbit(start-beside)) {
				return true
			}
		}
	}
	return false
}

// clearOf reports a path that keeps the terminal minima from every one of others,
// whether each flies on as it is or turns down this final.
func (p *foreseen) clearOf(others []otherAircraft, path contract.Path, horizon time.Duration) bool {
	own := contract.Projected{FromFt: p.ownship.AltitudeFtMSL, TargetFt: p.targetFt, Path: path}
	for _, other := range others {
		_, joining := p.paths(other.Track)
		for _, way := range []contract.Path{other.Track.Straight(), joining} {
			theirs := contract.Projected{FromFt: other.Track.AltitudeFtMSL, TargetFt: other.TargetFt, Path: way}
			if _, lost := minima.LossBetween(own, theirs, horizon); lost {
				return false
			}
		}
	}
	return true
}

// keptAway reports an arrival turned for traffic that is not turned back yet: the way
// back would bring it to the same traffic. After awayMost it is turned back whatever
// is there, and is worked like any other.
func (m *Module) keptAway(ctx context.Context, state State, input contract.Input) bool {
	vectoring := state.Vectoring
	if vectoring == nil || vectoring.AwayAt.IsZero() || state.Approach != nil || state.HandedTo != "" {
		return false
	}
	if since := input.Since().Sub(vectoring.AwayAt); since < awayLeast || since >= awayMost {
		return since < awayLeast
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn {
		return false
	}
	var from []otherAircraft
	for _, other := range m.others(ctx, input) {
		if other.Track.ID == vectoring.AwayFrom {
			from = append(from, other)
		}
	}
	ownship := input.World.Ownship
	heading, _ := f.wayBack(ownship)
	planned := m.foresee(ctx, state, input, ownship.HeadedFor(assignedLevel(state)))
	return !planned.clearOf(from, ownship.Vectored(heading), backClearFor)
}

// turnBack gives an arrival turned for traffic the way back to its final: a downwind,
// or a base from where it is.
func (m *Module) turnBack(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	vectoring := state.Vectoring
	if vectoring == nil || vectoring.AwayAt.IsZero() || state.Approach != nil {
		return contract.Outcome{}, false, nil
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *vectoring)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	heading, base := f.wayBack(input.World.Ownship)
	outcome, said, _, err := m.assignLooked(ctx, rec, state, input, f, heading, vectorsAmended{Again: true, Base: base})
	return outcome, said, err
}
