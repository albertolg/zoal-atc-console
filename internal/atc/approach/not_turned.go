package approach

import (
	"context"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Why an arrival foreseen to lose separation was not turned for it (traffic_turn.go).
//
// It is kept to be read back after a flight, and nothing is decided from it. A pair is
// written down when its reason changes and when it is over, not on every report.

// mostNotTurned bounds the pairs one aircraft is followed with.
const mostNotTurned = 8

// notTurned is the reason, and what stood in the way of each heading where none was
// clear.
type notTurned struct {
	TrackID    string        `json:"trackId"`
	Reason     string        `json:"reason"`
	InSeconds  int           `json:"inSeconds,omitempty"`
	DistanceNM float64       `json:"distanceNm,omitempty"`
	Headings   *headingsShut `json:"headings,omitempty"`
}

// headingsShut counts the headings tried by the first thing in the way of each.
type headingsShut struct {
	Final   int `json:"final,omitempty"`
	Traffic int `json:"traffic,omitempty"`
	Ground  int `json:"ground,omitempty"`
}

// turnsNoted is what changed since it was last written down: Pairs with a new reason,
// and Over the ones turned, gone, or no longer foreseen to lose separation.
type turnsNoted struct {
	At    time.Time   `json:"at"`
	Pairs []notTurned `json:"pairs,omitempty"`
	Over  []string    `json:"over,omitempty"`
}

const (
	notTurnedAlerted      = "safety_alert_given"
	notTurnedLevel        = "level_given"
	notTurnedOther        = "other_traffic_first"
	notTurnedLater        = "more_than_a_minute_away"
	notTurnedNoVectors    = "not_on_vectors"
	notTurnedCleared      = "cleared_for_approach"
	notTurnedEmergency    = "in_distress"
	notTurnedMissed       = "missed_or_broken_off"
	notTurnedUnsaid       = "instruction_still_to_be_said"
	notTurnedCircling     = "circling"
	notTurnedOnFinal      = "on_a_final"
	notTurnedLeftFinal    = "just_left_a_final"
	notTurnedLately       = "turned_lately"
	notTurnedOften        = "turned_often_enough"
	notTurnedNoFinal      = "final_not_drawn"
	notTurnedCurved       = "final_curves"
	notTurnedNotApproachs = "other_not_with_approach"
	notTurnedTheirs       = "other_is_the_one_to_turn"
	notTurnedNoHeading    = "no_heading_clear"
)

// turnsWithheld is the pairs looked at in one report, and why each was not turned.
type turnsWithheld struct {
	pairs   []notTurned
	planned foreseen
	others  []otherAircraft
	// turned is the track this arrival is turned for in this report.
	turned string
}

// because gives a pair its reason, in place of any it had.
func (w *turnsWithheld) because(other otherAircraft, found encounter, reason string) {
	w.forget(other)
	w.pairs = append(w.pairs, notTurned{
		TrackID: other.Track.ID, Reason: reason, InSeconds: int(found.After.Seconds()), DistanceNM: found.Miles,
	})
}

// done is this arrival turned for another.
func (w *turnsWithheld) done(other otherAircraft) {
	w.forget(other)
	w.turned = other.Track.ID
}

func (w *turnsWithheld) forget(other otherAircraft) {
	w.pairs = slices.DeleteFunc(w.pairs, func(p notTurned) bool { return p.TrackID == other.Track.ID })
}

// continues reports a pair not looked at in this report, or a little further off than
// an alert is for, that is still foreseen to lose separation (as alertsEnded has it).
func (w *turnsWithheld) continues(trackID string) bool {
	return slices.ContainsFunc(w.others, func(other otherAircraft) bool {
		if other.Track.ID != trackID {
			return false
		}
		_, lost := w.planned.loses(other, 2*alertHorizon)
		return lost
	})
}

// changed is what is to be written down, and false for nothing.
func (w *turnsWithheld) changed(state State, at time.Time) (turnsNoted, bool) {
	noted := turnsNoted{At: at}
	left := 0
	for _, kept := range state.NotTurned {
		seen := slices.ContainsFunc(w.pairs, func(p notTurned) bool { return p.TrackID == kept.TrackID })
		if seen || kept.TrackID != w.turned && w.continues(kept.TrackID) {
			left++
			continue
		}
		noted.Over = append(noted.Over, kept.TrackID)
	}
	for _, pair := range w.pairs {
		at := slices.IndexFunc(state.NotTurned, func(p notTurned) bool { return p.TrackID == pair.TrackID })
		if at >= 0 && state.NotTurned[at].Reason == pair.Reason {
			continue
		}
		if at < 0 {
			if left == mostNotTurned {
				continue
			}
			left++
		}
		noted.Pairs = append(noted.Pairs, pair)
	}
	return noted, len(noted.Pairs)+len(noted.Over) > 0
}

// keepApart is safetyAlert, with why nobody was turned written down beside whatever it
// decided.
func (m *Module) keepApart(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	outcome, said, err := m.safetyAlert(ctx, rec, state, input)
	if err != nil {
		return outcome, said, err
	}
	noted, changed := rec.turns.changed(state, input.Since())
	if !changed {
		return outcome, said, nil
	}
	if !said {
		rec.Add(eventTurnsNoted, noted)
		return outcome, false, nil
	}
	event, err := contract.Event(eventTurnsNoted, noted)
	if err != nil {
		return contract.Outcome{}, true, err
	}
	outcome.Events = append(outcome.Events, event)
	return outcome, true, nil
}

// noteTurns keeps the reasons to compare the next report's with.
func (s *State) noteTurns(noted turnsNoted) {
	s.NotTurned = slices.DeleteFunc(slices.Clone(s.NotTurned), func(p notTurned) bool {
		return slices.Contains(noted.Over, p.TrackID) ||
			slices.ContainsFunc(noted.Pairs, func(q notTurned) bool { return q.TrackID == p.TrackID })
	})
	for _, pair := range noted.Pairs {
		s.NotTurned = append(s.NotTurned, notTurned{TrackID: pair.TrackID, Reason: pair.Reason})
	}
}
