package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival cleared for its approach that is not flying it.
//
// Once cleared, an arrival is left to join the final and is worked no more. One
// that heard the clearance and flies away from the final all the same, or that
// went around with nobody told, would fly on for good. Its clearance is cancelled
// and it is vectored again: "cancel approach clearance, turn left heading zero
// niner five".
//
// A turn onto final counts anywhere. An approach joined from the arrival, or begun at a
// fix, is the pilot's own navigation (ownWay), and counts only past its runway, where
// none of it is left but the missed approach. A visual and a curved approach never count.

const (
	// notJoiningNM is how far from the final an aircraft has to be. One turned on
	// from a steep base goes through the final by up to a mile and a half before it
	// is on it.
	notJoiningNM = 2.0
	// notJoiningFor and notJoiningReports are for how long, and in how many
	// positions, each further away than the last, before it is plain. A turn all the
	// way round takes a minute.
	notJoiningFor     = 90 * time.Second
	notJoiningReports = 4
	// notJoiningEvery is the least time between two positions counted, and
	// furtherNM the least distance.
	notJoiningEvery = 10 * time.Second
	furtherNM       = 0.1
	// pastRunwayNM is how far past the runway the pilot's own way to it is over, and
	// further than an aircraft circles to land (4.5 miles at most).
	pastRunwayNM = 5.0
	// oldPosition is one too old to count.
	oldPosition = 10 * time.Second
	// climbingFpm is an aircraft climbing, which may be going around.
	climbingFpm = 300.0
	// mostCancelled is how many clearances are cancelled this way for one arrival.
	// A pilot who flies none of them is not given one after another.
	mostCancelled = 2

	// reasonNotJoining is the reason such a clearance is withdrawn for.
	reasonNotJoining = "not_joining_the_final"
)

// Leaving is an arrival cleared for its approach seen flying away from it: since
// when, in how many positions, and how far from the final and from the runway it
// was in the last of them.
type Leaving struct {
	Since    time.Time `json:"since"`
	At       time.Time `json:"at"`
	Reports  int       `json:"reports"`
	FinalNM  float64   `json:"finalNm"`
	RunwayNM float64   `json:"runwayNm"`
}

// leavingNoted is the event that keeps the mark; none clears it.
type leavingNoted struct {
	Leaving *Leaving `json:"leaving,omitempty"`
}

// plain reports a mark that has stood long enough to act on.
func (l *Leaving) plain() bool {
	return l != nil && l.Reports >= notJoiningReports && l.At.Sub(l.Since) >= notJoiningFor
}

// clearedAlone is an arrival whose clearance for an instrument approach was heard and
// which nobody else is working: not with Tower, not going around, not in an emergency.
func clearedAlone(state State) bool {
	cleared := state.Approach
	return cleared != nil && (cleared.Heard || cleared.ReadBack) &&
		!cleared.Curved && cleared.Ident != "" && cleared.Kind != "visual" &&
		state.HandedTo == "" && !state.OnMissed && !state.MissedPending && !state.BrokenOff && state.Emergency == nil
}

// ownWay reports a clearance that leaves the way to the final to the pilot: along the
// arrival or from a fix, with no turn onto final in it.
func (c *Clearance) ownWay() bool { return !c.OffRoute || c.From != "" }

// noteLeaving keeps the mark of an arrival flying away from the final it was
// cleared for, and hands it back as it now is.
func (m *Module) noteLeaving(ctx context.Context, rec *recorder, state State, input contract.Input) *Leaving {
	last := state.Leaving
	if clearedAlone(state) && input.Since().Sub(input.World.ObservedAt) > oldPosition {
		// The mark stands, and nothing is decided from it on this report.
		return nil
	}
	away := m.leaving(ctx, state, input)
	switch {
	case away == nil:
		if last != nil {
			rec.Add(eventLeavingNoted, leavingNoted{})
		}
		return nil
	case last == nil:
	case away.FinalNM < last.FinalNM-furtherNM || away.RunwayNM < last.RunwayNM-furtherNM && away.FinalNM < last.FinalNM+furtherNM:
		// Nearer than it was: the count begins again from here.
	case away.At.Sub(last.At) < notJoiningEvery || away.FinalNM < last.FinalNM+furtherNM && away.RunwayNM < last.RunwayNM+furtherNM:
		return last
	default:
		away.Since, away.Reports = last.Since, last.Reports+1
	}
	rec.Add(eventLeavingNoted, leavingNoted{Leaving: away})
	return away
}

// leaving is where an arrival is that is off the final it was cleared for and
// flying away from it, nil for any other.
func (m *Module) leaving(ctx context.Context, state State, input contract.Input) *Leaving {
	ownship := input.World.Ownship
	if !clearedAlone(state) || ownship.OnGround || ownship.GroundspeedKts <= 0 {
		return nil
	}
	f, drawn := m.clearedFinal(ctx, state, input)
	if !drawn || f.aligned(ownship) {
		return nil
	}
	here := ownship.Position()
	if state.Approach.ownWay() {
		// Climbing or not: this far past the runway, a missed approach has been
		// reported or will not be.
		if outbound, _ := f.position(here.LatitudeDeg, here.LongitudeDeg); outbound > -pastRunwayNM {
			return nil
		}
		if _, _, flying := m.onArrival(ctx, state, input, f.field, state.Approach.Runway); flying {
			// An arrival may lead past the far end of the runway on its way round.
			return nil
		}
	} else if ownship.VerticalSpeedFpm > climbingFpm {
		return nil
	}
	there := here.Ahead(ownship.HeadingDeg, ownship.GroundspeedKts, notJoiningEvery)
	finalNM, runwayNM := f.offBy(here.LatitudeDeg, here.LongitudeDeg)
	finalNext, runwayNext := f.offBy(there.LatitudeDeg, there.LongitudeDeg)
	if finalNM < notJoiningNM || finalNext < finalNM-furtherNM || runwayNext <= runwayNM && finalNext <= finalNM {
		return nil
	}
	return &Leaving{Since: input.Since(), At: input.Since(), Reports: 1, FinalNM: finalNM, RunwayNM: runwayNM}
}

// offBy is how far a point is from the final, which begins at the runway, and from
// the runway itself.
func (f *final) offBy(latitude, longitude float64) (finalNM, runwayNM float64) {
	outbound, left := f.position(latitude, longitude)
	runwayNM = math.Hypot(outbound, left)
	if outbound <= 0 {
		return runwayNM, runwayNM
	}
	return math.Abs(left), runwayNM
}

// vectorAgain cancels the approach clearance of an arrival plainly not flying it,
// and gives it a heading back.
func (m *Module) vectorAgain(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !state.Leaving.plain() || !clearedAlone(state) || state.Cancelled >= mostCancelled {
		return contract.Outcome{}, false, nil
	}
	f, drawn := m.clearedFinal(ctx, state, input)
	if !drawn {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	if state.Approach.ownWay() && ownship.AltitudeFtMSL < f.missedClimbFt(ownship)-levelBandFt {
		// Low over the field, it climbs before it is turned.
		return contract.Outcome{}, false, nil
	}
	vectoring := Vectoring{Runway: state.Approach.Runway, Ident: state.Approach.Ident, AltitudeFt: f.joinAltitude(ownship)}
	timers := cancelOutstanding(state)
	heading, base := f.wayBack(ownship)
	again := *rec
	again.Add(eventApproachWithdrawn, approachWithdrawn{ID: state.Approach.ID, Reason: reasonNotJoining})
	again.Add(eventVectorsStarted, vectorsStarted{Vectoring: vectoring})
	state.Approach, state.Vectoring = nil, &vectoring
	outcome, said, err := m.assignHeading(ctx, &again, state, input, f, heading, vectorsAmended{Again: true, Base: base}, line("cancel_approach"))
	if err != nil || !said || outcome.Transmission == nil {
		return contract.Outcome{}, false, err
	}
	outcome.Timers = append(outcome.Timers, timers...)
	outcome.Transmission.Elements = append(
		[]contract.Element{contract.Actionless(contract.ElementCancelApproach)}, outcome.Transmission.Elements...)
	return outcome, true, nil
}

// missedClimbFt is how high an aircraft on the missed approach is before it is
// vectored again: where that climbs to, or where the final is joined if it is lower.
func (f *final) missedClimbFt(ownship contract.AircraftState) float64 {
	joined := f.joinAltitude(ownship)
	if missed := missedAltitude(f.procedure); missed > 0 {
		return float64(min(missed, joined))
	}
	return float64(joined)
}
