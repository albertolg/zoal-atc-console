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
// An aircraft on a base does not fly on through the final, and the one coming
// the other way does not either. Projected straight, two arrivals turning onto
// one final from its two sides met head on, and into Washington on 13 December
// that was most of the thirty alerts on one channel (A86). An arrival crossing
// the final this aircraft is bound for is taken to turn down it where it gets
// there. Whether two aircraft are in unsafe proximity is still asked of
// straight lines (unsafe): a controller does not bet that on a turn neither
// has made.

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
}

func (m *Module) foresee(ctx context.Context, state State, input contract.Input, targetFt float64) foreseen {
	f, bound := m.boundFor(ctx, state, input)
	return foreseen{ownship: input.World.Ownship, targetFt: targetFt, final: f, bound: bound}
}

// paths is the way this aircraft and another are each expected to fly.
func (p *foreseen) paths(track contract.Track) (own, theirs contract.Path) {
	if !p.bound {
		return p.ownship.Straight(), track.Straight()
	}
	state := trackState(track)
	state.GroundspeedKts = track.GroundspeedKts
	return p.final.onto(p.ownship), p.final.onto(state)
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
// the final it is cleared for and turning onto (A38).
func (m *Module) unsafe(ctx context.Context, state State, input contract.Input, targetFt float64, other otherAircraft) (encounter, bool) {
	as := m.flownAs(ctx, state, input)
	return contract.TerminalProximity.With(as, targetFt, other)
}

// theirsToWork reports a pair this position works once, through the other
// aircraft: the one farther from the field is the one behind in the sequence,
// and moving it costs least. Both were worked into Washington, each about the
// other, and the channel carried every encounter twice (A86). A real alert is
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
