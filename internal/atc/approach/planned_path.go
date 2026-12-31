package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// What separation is planned from: the way each arrival is going to fly.
//
// An arrival crossing the final this aircraft is bound for is taken to turn
// down it on reaching it. Projected straight, two arrivals turning onto one
// final from its two sides would falsely appear to meet head on. Unsafe
// proximity is judged from flownAs instead, without assuming the other
// aircraft makes its turn.

// onto is the way an arrival flies to this final: as it is going until it
// reaches the course, and down the course from there. An aircraft not turning
// onto it is projected as it is going.
func (f *final) onto(aircraft contract.AircraftState) contract.Path {
	straight := aircraft.Straight()
	out, left := f.position(aircraft.LatitudeDeg, aircraft.LongitudeDeg)
	if out <= 0 || out > interceptMaxNM || math.Abs(left) > interceptLateralNM || !f.converging(aircraft) ||
		aircraft.GroundspeedKts <= 0 {
		return straight
	}
	// Miles a minute toward the course.
	across := math.Sin(angleBetween(aircraft.HeadingDeg, f.trueCourse)*math.Pi/180) * aircraft.GroundspeedKts / 60
	there := straight(time.Minute)
	_, after := f.position(there.LatitudeDeg, there.LongitudeDeg)
	if math.Abs(after) >= math.Abs(left) && math.Signbit(after) == math.Signbit(left) {
		if math.Abs(left) > onFinalLateralNM {
			return straight
		}
		across = 0
	}
	var until time.Duration
	if across != 0 && math.Abs(left) > establishedNM {
		until = time.Duration(math.Abs(left/across) * float64(time.Minute))
	}
	joined := straight(until)
	return func(elapsed time.Duration) geo.Point {
		if elapsed <= until {
			return straight(elapsed)
		}
		return joined.Ahead(f.trueCourse, aircraft.GroundspeedKts, elapsed-until)
	}
}

// boundFor is the final this aircraft is being taken to, or flying.
func (m *Module) boundFor(ctx context.Context, state State, input contract.Input) (final, bool) {
	if f, drawn := m.clearedFinal(ctx, state, input); drawn {
		return f, true
	}
	if f, drawn := m.visualFinal(ctx, state, input); drawn {
		return f, true
	}
	if state.Vectoring == nil {
		return final{}, false
	}
	f, _, drawn := m.vectoredApproach(ctx, input, *state.Vectoring)
	return f, drawn
}

// foreseen is this aircraft and the ways it and the others are expected to fly.
type foreseen struct {
	ownship  contract.AircraftState
	targetFt float64
	final    final
	bound    bool
	// turning is the way this aircraft goes on where it is still turning onto a heading it
	// has heard, and nil where it is not.
	turning contract.Path
}

func (m *Module) foresee(ctx context.Context, state State, input contract.Input, targetFt float64) foreseen {
	f, bound := m.boundFor(ctx, state, input)
	planned := foreseen{ownship: input.World.Ownship, targetFt: targetFt, final: f, bound: bound}
	if heading, turning := turningOnto(state, input); turning {
		planned.turning = throughTurn(planned.ownship, heading, planned.onward)
	}
	return planned
}

// onward is the way an aircraft goes from its heading: down the final this one is bound
// for on reaching it, and otherwise straight on.
func (p *foreseen) onward(aircraft contract.AircraftState) contract.Path {
	if !p.bound {
		return aircraft.Straight()
	}
	return p.final.onto(aircraft)
}

// turningOnto is the true heading an aircraft has heard and is still turning onto. In the
// turn its nose points somewhere it is not going. One cleared for its approach turns onto
// the final instead.
func turningOnto(state State, input contract.Input) (float64, bool) {
	assigned := state.Assigned
	if state.Approach != nil || input.World.Ownship.GroundspeedKts <= 0 || assigned == nil || !assigned.Heard && !assigned.ReadBack || assigned.HeadingDeg == 0 || assigned.HeadingKept || assigned.Orbit ||
		assigned.At.IsZero() || input.Since().Sub(assigned.At) >= turningWindow ||
		math.Abs(angleBetween(flownTrack(input.World.Ownship), assigned.HeadingTrueDeg)) <= onHeadingDeg {
		return 0, false
	}
	return assigned.HeadingTrueDeg, true
}

const (
	// turnBegins is the straight leg AircraftState.Vectored starts with, while the words
	// are said and answered. An aircraft in its turn already has that behind it.
	turnBegins = 12 * time.Second
	// turnSampled is how finely a turn is followed to its end.
	turnSampled = 2 * time.Second
)

// throughTurn is the way an aircraft turning goes: round onto the heading, and from there
// as further has it.
func throughTurn(aircraft contract.AircraftState, trueHeadingDeg float64, further func(contract.AircraftState) contract.Path) contract.Path {
	start, speed := aircraft, aircraft.GroundspeedKts
	at := aircraft.Position()
	at = at.Ahead(flownTrack(aircraft)+180, speed, turnBegins)
	start.LatitudeDeg, start.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
	turn := start.Vectored(trueHeadingDeg)
	ends := time.Duration(0)
	for ; ends < turningWindow; ends += turnSampled {
		here, next := turn(turnBegins+ends), turn(turnBegins+ends+time.Second)
		if math.Abs(angleBetween(here.BearingTo(next), trueHeadingDeg)) < 1 {
			break
		}
	}
	out, rolled := turn(turnBegins+ends), aircraft
	rolled.LatitudeDeg, rolled.LongitudeDeg = out.LatitudeDeg, out.LongitudeDeg
	rolled.HeadingDeg, rolled.GroundTrackDeg = trueHeadingDeg, trueHeadingDeg
	onward := further(rolled)
	return func(elapsed time.Duration) geo.Point {
		if elapsed < ends {
			return turn(turnBegins + elapsed)
		}
		return onward(elapsed - ends)
	}
}

// paths is the way this aircraft and another are each expected to fly. Another's track does
// not say that it is turning, or onto what.
func (p *foreseen) paths(track contract.Track) (own, theirs contract.Path) {
	own, theirs = p.turning, track.Straight()
	if own == nil {
		own = p.onward(p.ownship)
	}
	if p.bound {
		state := trackState(track)
		state.GroundspeedKts = track.GroundspeedKts
		theirs = p.final.onto(state)
	}
	return own, theirs
}

// loses predicts a loss of the terminal minima between this aircraft and
// another, each flown the way it is going to be (5-5-4, 4-5-1).
func (p *foreseen) loses(other otherAircraft, horizon time.Duration) (encounter, bool) {
	ownPath, theirPath := p.paths(other.Track)
	own := contract.Projected{FromFt: p.ownship.AltitudeFtMSL, TargetFt: p.targetFt, Path: ownPath}
	theirs := contract.Projected{FromFt: other.Track.AltitudeFtMSL, TargetFt: other.TargetFt, Path: theirPath}
	loss, lost := minima.LossBetween(own, theirs, horizon)
	return other.EncounterWith(loss), lost
}

// unsafe is 2-1-6's question: whether the two come into unsafe proximity if
// neither does anything. This aircraft is projected as flownAs has it, down
// the final it is cleared for and turning onto.
func (m *Module) unsafe(ctx context.Context, state State, input contract.Input, targetFt float64, other otherAircraft) (encounter, bool) {
	as := m.flownAs(ctx, state, input)
	return contract.TerminalProximity.With(as, targetFt, other)
}

// theirsToWork reports a pair this position works through the other aircraft,
// so each encounter is worked once. The one farther from the field is worked:
// it is behind in the sequence, and moving it costs least. A real alert is
// said to both.
func (m *Module) theirsToWork(ctx context.Context, input contract.Input, other otherAircraft) bool {
	if other.Station == "" || other.Station != input.Station.ID || m.airports == nil {
		return false
	}
	field, known, err := m.airports.Airport(ctx, input.Station.Facility)
	if err != nil || !known {
		return false
	}
	fieldPosition := field.Position()
	if !fieldPosition.Usable() {
		return false
	}
	own := fieldPosition.DistanceNM(input.World.Ownship.Position())
	theirs := fieldPosition.DistanceNM(other.Track.Position())
	if own == theirs {
		return other.Track.FlightID > input.Flight.ID
	}
	return theirs > own
}

// comingClose reports traffic whose "proximity may diminish to less than the
// applicable separation minima" (2-1-21): coming inside three miles in the next
// two minutes, the way each is going to fly. How near its level is nearest's.
func (m *Module) comingClose(ctx context.Context, state State, input contract.Input) func(contract.Track) bool {
	planned := m.foresee(ctx, state, input, 0)
	return func(track contract.Track) bool {
		own, theirs := planned.paths(track)
		for elapsed := time.Duration(0); elapsed <= alertHorizon; elapsed += comingCloseSample {
			now, next := own(elapsed), own(elapsed+comingCloseSample)
			miles := now.DistanceNM(theirs(elapsed))
			if miles < terminalMinimumNM && next.DistanceNM(theirs(elapsed+comingCloseSample)) <= miles {
				return true
			}
		}
		return false
	}
}

const comingCloseSample = 5 * time.Second
