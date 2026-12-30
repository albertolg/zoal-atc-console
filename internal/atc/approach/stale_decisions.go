package approach

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What this position says of its own accord is true only for a while.
//
// When the channel is busy, words decided from the radar can wait until they
// no longer fit where the aircraft is. So a vector, a level, a speed and a
// traffic call carry the moment they stop being true (Transmission.StaleAt).
// One still waiting then is never said, and the record is put back as it was
// before it, so the next report decides again from where the aircraft is,
// keeping the first one's place in line. An answer to a pilot, a handoff and a
// change of runway stay true, and are said however late. A clearance for an approach
// does not (clearance_life.go).

const (
	// calledFor is how long traffic, an alert or the field stays roughly where
	// it was called: at 250 knots, three miles.
	calledFor = 45 * time.Second
	// vectoredFor is how long a heading is right from where the aircraft has got
	// to.
	vectoredFor = 60 * time.Second
	// turnedOnFor is the same for the turn onto final. It is decided on a gap of
	// four miles, and an aircraft flying away from the field loses nearly that in
	// half a minute.
	turnedOnFor = 30 * time.Second
	// turnOnAhead is how far up the line the turn onto final goes: past the
	// headings, levels and answers of the last two minutes. It has the shortest
	// life of any instruction, and at the back of a full line it is out of date
	// before it is reached. So does the turn back out of an arrival that cannot
	// join its final yet: until it hears, it is flying at that final and at
	// whoever is on it.
	turnOnAhead = 2 * time.Minute
	// levelledFor is how long a level or a speed is right, which depends less
	// on where the aircraft is.
	levelledFor = 90 * time.Second
	// unheardWindow is how long past its life an instruction waits for word of
	// what became of it before this position works the aircraft without it.
	unheardWindow = 15 * time.Second
)

const (
	eventRadarDecided = "approach.radar_decided"
	eventUnsaid       = "approach.unsaid"
	eventAnswered     = "approach.answered"
	eventTriedAgain   = "approach.tried_again"
)

// radarDecision is something said of this position's own accord and not yet
// heard, with the record as it was before it.
type radarDecision struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Since is when the first of the run it belongs to was decided. Instructs
	// is whether it told the aircraft to do anything, and Calls whether it
	// called traffic; together they say which parts of the record are put
	// back.
	Since     time.Time `json:"since"`
	Instructs bool      `json:"instructs,omitempty"`
	Calls     bool      `json:"calls,omitempty"`
	Before    worked    `json:"before"`
	// AltitudeFt and HeadingTrueDeg are of the assignment it put on record, to know
	// them again where a newer one carries them on (takenFrom).
	AltitudeFt     int     `json:"altitudeFt,omitempty"`
	HeadingTrueDeg float64 `json:"headingTrueDeg,omitempty"`
	// SpeedResumed is one that ended the speed assigned.
	SpeedResumed bool `json:"speedResumed,omitempty"`
	// UrgentTrack is the traffic an urgent alert was for.
	UrgentTrack string `json:"urgentTrack,omitempty"`
}

// worked is the part of the record a radar decision changes.
type worked struct {
	Assigned      *Assignment `json:"assigned,omitempty"`
	Approach      *Clearance  `json:"approach,omitempty"`
	Withdrawn     *Clearance  `json:"withdrawn,omitempty"`
	Resaid        uint8       `json:"resaid,omitempty"`
	Cancelled     uint8       `json:"cancelled,omitempty"`
	Vectoring     *Vectoring  `json:"vectoring,omitempty"`
	OffArrival    bool        `json:"offArrival,omitempty"`
	WantedFt      int         `json:"wantedFt,omitempty"`
	OverGround    bool        `json:"wantedOverGround,omitempty"`
	SpeedKts      int         `json:"speedKts,omitempty"`
	SpeedAt       time.Time   `json:"speedAt,omitzero"`
	BrokenOff     bool        `json:"brokenOff,omitempty"`
	MissedPending bool        `json:"missedPending,omitempty"`
	FieldInSight  bool        `json:"fieldInSight,omitempty"`
	Altimeter     bool        `json:"altimeter,omitempty"`
	AlertedTracks []string    `json:"alertedTracks,omitempty"`
	UrgentTracks  []string    `json:"urgentTracks,omitempty"`
	AlertedAt     time.Time   `json:"alertedAt,omitzero"`
	ClimbedAt     time.Time   `json:"climbedAt,omitzero"`
	TurnedAt      time.Time   `json:"turnedAt,omitzero"`
	TurnsAway     uint8       `json:"turnsAway,omitempty"`
	CalledTracks  []string    `json:"calledTracks,omitempty"`
	TrafficCalled uint8       `json:"trafficCalled,omitempty"`
}

func (s *State) worked() worked {
	return worked{
		Assigned: s.Assigned, Approach: s.Approach, Withdrawn: s.Withdrawn, Resaid: s.Resaid,
		Cancelled: s.Cancelled, Vectoring: s.Vectoring, OffArrival: s.OffArrival,
		WantedFt: s.WantedFt, OverGround: s.WantedOverGround, SpeedKts: s.SpeedKts, SpeedAt: s.SpeedAt, BrokenOff: s.BrokenOff,
		MissedPending: s.MissedPending, FieldInSight: s.FieldInSight, Altimeter: s.AltimeterGiven,
		AlertedTracks: s.AlertedTracks, UrgentTracks: s.UrgentTracks, AlertedAt: s.AlertedAt, ClimbedAt: s.ClimbedAt,
		TurnedAt: s.TurnedAt, TurnsAway: s.TurnsAway,
		CalledTracks: s.CalledTracks, TrafficCalled: s.TrafficCalled,
	}
}

// maxUnplayed is how many instructions in a row are worked out again for a
// cockpit that did not hear them. After that its radio is taken not to be
// working, or the pilot to be on another channel, and this position gives no
// more than one every triedAgainAfter of its own accord until something has
// played there. Alerts and answers do not wait for that.
const maxUnplayed = 2

// triedAgainAfter is how long a silent cockpit is left between two tries. A pilot
// who does not know that nothing plays does not call either, so a position that
// never tried again would leave the aircraft on its last heading for good.
const triedAgainAfter = time.Minute

// triedAgain is something said of this position's own accord to a silent cockpit.
type triedAgain struct {
	At time.Time `json:"at"`
}

// silent reports a cockpit that played none of the last instructions.
func (s *State) silent() bool { return s.Unplayed >= maxUnplayed }

// leftAlone reports a silent cockpit tried less than triedAgainAfter ago.
func (s *State) leftAlone(at time.Time) bool {
	return s.silent() && at.Sub(s.TriedAt) < triedAgainAfter
}

// tried notes a try at a silent cockpit, which the next one waits triedAgainAfter
// for.
func tried(state State, input contract.Input, outcome contract.Outcome, err error) (contract.Outcome, error) {
	if err != nil || !state.silent() || outcome.Transmission == nil {
		return outcome, err
	}
	event, err := contract.Event(eventTriedAgain, triedAgain{At: input.Since()})
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append(outcome.Events, event)
	return outcome, nil
}

// goneBackOn reports a decision to put back as it was because it was not
// heard. One dropped as out of date always is. One that was not sent or not
// played is only where it instructed the aircraft, which would otherwise be
// left with an instruction on record it never got, and an urgent alert, which is
// decided again (alertAgain). Traffic called in any other way is not.
func goneBackOn(decision radarDecision, reason string) bool {
	return reason == contract.DeliveryStale || decision.Instructs && !decision.Calls || decision.UrgentTrack != ""
}

// unsaid is a transmission that never went out, and the level the aircraft is
// left with, for the shared record.
type unsaid struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Unplayed is one that went out and was not heard. Its turn on the channel
	// is spent, and what replaces it does not keep its place in line.
	Unplayed bool `json:"unplayed,omitempty"`
}

// perishable gives what observe decided to say its lifetime, and records the
// state before it, to go back to if it is never said.
func perishable(state State, input contract.Input, outcome contract.Outcome) (contract.Outcome, error) {
	life, instructs := lifeOf(state, outcome)
	if life == 0 {
		return outcome, nil
	}
	decision := radarDecision{
		ID: outcome.Transmission.ID, At: input.Since(), Since: input.Since(), Instructs: instructs, Before: state.worked(),
	}
	if err := decision.gives(outcome); err != nil {
		return contract.Outcome{}, err
	}
	again, err := decision.calls(outcome)
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Transmission.StaleAt = input.Since().Add(life)
	if again || state.silent() && outcome.Transmission.Category != contract.CategorySafetyAlert {
		// It takes its place behind everybody waiting, because it may play to nobody.
		return withDecision(outcome, decision)
	}
	if instructs && !state.OwedSince.IsZero() {
		decision.Since = state.OwedSince
		outcome.Transmission.OwedSince = state.OwedSince
	}
	if last, waited := state.lastGivenUpOn(input.Since()); instructs && waited && outcome.Transmission.OwedSince.IsZero() {
		// Just behind it, so that nothing for this aircraft is said out of order.
		decision.Since = last.Since.Add(time.Millisecond)
		outcome.Transmission.OwedSince = decision.Since
	}
	if place := placeInLine(state, decision, life, outcome); outcome.Transmission.OwedSince.IsZero() && place.Before(decision.At) ||
		place.Before(outcome.Transmission.OwedSince) {
		// Only the order of the line changes. The turn is said sooner after it was
		// decided, and still never after its life.
		outcome.Transmission.OwedSince = place
	}
	return withDecision(outcome, decision)
}

// lastGivenUpOn is the last instruction, where it is still in line and this position
// no longer waits for it. It is reported dropped only when it reaches the front. On a
// channel with a longer line than that, each one after it would go to the back, and be
// out of date in its turn.
func (s *State) lastGivenUpOn(at time.Time) (radarDecision, bool) {
	for _, d := range slices.Backward(s.Unheard) {
		if d.Instructs {
			return d, at.Sub(d.At) > vectoredFor
		}
	}
	return radarDecision{}, false
}

// withDecision records what was decided ahead of the events that carry it out.
func withDecision(outcome contract.Outcome, decision radarDecision) (contract.Outcome, error) {
	event, err := contract.Event(eventRadarDecided, decision)
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append([]contract.DomainEvent{event}, outcome.Events...)
	return outcome, nil
}

// calls records the traffic the decision called, and reports an alert given again.
func (d *radarDecision) calls(outcome contract.Outcome) (again bool, err error) {
	for _, event := range outcome.Events {
		switch event.Kind {
		case eventTrafficCalled:
			d.Calls = true
		case eventSafetyAlert:
			payload, err := contract.DecodeEvent[safetyAlert](contract.RoleApproach, event)
			if err != nil {
				return false, err
			}
			d.Calls, again = true, payload.Again
			if payload.urgent() {
				d.UrgentTrack = payload.TrackID
			}
		case eventTerrainAlert:
			payload, err := contract.DecodeEvent[terrainAlerted](contract.RoleApproach, event)
			if err != nil {
				return false, err
			}
			again = payload.Again
		}
	}
	return again, nil
}

// gives records the level and heading the decision assigned.
func (d *radarDecision) gives(outcome contract.Outcome) error {
	for _, event := range outcome.Events {
		if event.Kind != eventAltitudeIssued {
			continue
		}
		payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		gave := payload.Assignment
		d.AltitudeFt, d.HeadingTrueDeg, d.SpeedResumed = gave.AltitudeFt, gave.HeadingTrueDeg, gave.SpeedResumed
	}
	return nil
}

// placeInLine is when a decision takes its place in line: before it was made for a
// turn onto final and for one back out, with nothing outstanding, and when it was
// made for every other. The turn back out also stays behind the traffic this
// aircraft was called and has not heard, whose clock position is from before it.
func placeInLine(state State, decision radarDecision, life time.Duration, outcome contract.Outcome) time.Time {
	backOut := turnsBackOut(outcome)
	if life != turnedOnFor && !backOut || !nothingOutstanding(state) {
		return decision.At
	}
	place := decision.At.Add(-turnOnAhead)
	if !backOut {
		return place
	}
	for _, called := range state.Unheard {
		if !called.Since.Before(place) {
			place = called.Since.Add(time.Millisecond)
		}
	}
	return place
}

// turnsBackOut reports a heading that sends an arrival back out, away from a final
// it cannot join yet.
func turnsBackOut(outcome contract.Outcome) bool {
	return slices.ContainsFunc(outcome.Events, func(event contract.DomainEvent) bool {
		if event.Kind != eventVectorsAmended {
			return false
		}
		payload, err := contract.DecodeEvent[vectorsAmended](contract.RoleApproach, event)
		return err == nil && payload.Extended
	})
}

// nothingOutstanding reports that the aircraft has heard, and read back, every
// instruction this position gave it. Words put ahead of one still in line would be
// flown first, and the older one after them.
func nothingOutstanding(state State) bool {
	return state.Answered == nil && (state.Assigned == nil || state.Assigned.ReadBack) &&
		!slices.ContainsFunc(state.Unheard, func(d radarDecision) bool { return d.Instructs })
}

// answered records the state before an answer that gave the pilot a heading, a
// level or a speed, to go back to if it never reaches them. The answer stays
// true however late it is said, so it has no lifetime. A clearance for an
// approach is not recorded here: one not delivered is withdrawn. Nothing waits
// on it as on a decision of this position's own (waitingToBeSaid).
func answered(state State, input contract.Input, outcome contract.Outcome) (contract.Outcome, error) {
	if outcome.Transmission == nil {
		return outcome, nil
	}
	instructs := false
	before := state
	for _, event := range outcome.Events {
		switch event.Kind {
		case eventHandedOff, eventRunwayChanged, eventEmergencyDeclared, eventPassingThrough, eventApproachCleared:
			return outcome, nil
		case eventAltitudeIssued:
			instructs = true
		case eventMissedApproach:
			// The approach is over whether or not the pilot heard the answer.
			if err := before.apply(event); err != nil {
				return contract.Outcome{}, err
			}
		}
	}
	if !instructs {
		return outcome, nil
	}
	decision := radarDecision{
		ID: outcome.Transmission.ID, At: input.Since(), Since: input.Since(), Instructs: true, Before: before.worked(),
	}
	if err := decision.gives(outcome); err != nil {
		return contract.Outcome{}, err
	}
	event, err := contract.Event(eventAnswered, decision)
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append([]contract.DomainEvent{event}, outcome.Events...)
	return outcome, nil
}

// lifeOf is how long what was decided stays true, and whether it instructs;
// zero for words that stay true however late they are said.
func lifeOf(state State, outcome contract.Outcome) (time.Duration, bool) {
	if outcome.Transmission == nil {
		return 0, false
	}
	life, instructs := time.Duration(0), false
	if outcome.Transmission.Category == contract.CategoryAdvisory || outcome.Transmission.Category == contract.CategorySafetyAlert {
		life = calledFor
	}
	for _, event := range outcome.Events {
		switch event.Kind {
		case eventHandedOff, eventRunwayChanged, eventEmergencyDeclared, eventPassingThrough:
			return 0, false
		case eventTerrainAlert:
			life = calledFor
		case eventSafetyAlert:
			// A climb for traffic level with it goes to a level others use, and a turn
			// is clear of where they were.
			if payload, err := contract.DecodeEvent[safetyAlert](contract.RoleApproach, event); err == nil && (payload.FromLevel || payload.Kind == alertTurned || payload.urgent()) {
				life = calledFor
			}
		case eventApproachCleared:
			payload, err := contract.DecodeEvent[approachCleared](contract.RoleApproach, event)
			if state.Vectoring == nil && (err != nil || payload.Clearance.HeadingDeg == 0) {
				// A clearance with no turn in it is true while the aircraft can
				// still fly it (clearanceStands). One with a turn is not, whether
				// or not the aircraft was on vectors.
				return 0, false
			}
			life, instructs = turnedOnFor, true
		case eventAltitudeIssued:
			instructs = true
			payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, event)
			if err != nil || life != 0 {
				continue
			}
			life = levelledFor
			if payload.Assignment.HeadingTrueDeg != 0 && (state.Assigned == nil ||
				payload.Assignment.HeadingTrueDeg != state.Assigned.HeadingTrueDeg) {
				life = vectoredFor
			}
		}
	}
	return life, instructs
}

// waitingToBeSaid reports that the last instruction given of this position's
// own accord has neither played nor been dropped, within the time either
// takes.
func waitingToBeSaid(state State, input contract.Input) bool {
	return state.Assigned != nil && !state.Assigned.Heard && !state.Assigned.ReadBack &&
		slices.ContainsFunc(state.Unheard, func(d radarDecision) bool { return d.ID == state.Assigned.ID }) &&
		input.Since().Sub(state.Assigned.At) < vectoredFor+unheardWindow
}

// clearanceWaiting reports a turn onto final still waiting for the channel. What
// is said after it would play behind it, and by its own words the aircraft is
// already doing something else.
func clearanceWaiting(state State, input contract.Input) bool {
	cleared := state.Approach
	return cleared != nil && !cleared.Heard && !cleared.ReadBack &&
		slices.ContainsFunc(state.Unheard, func(d radarDecision) bool { return d.ID == cleared.ID }) &&
		input.Since().Sub(cleared.At) < turnedOnFor+unheardWindow
}

const (
	// mostUnheard bounds what is kept to go back to, instructions and calls each,
	// and longestUnheard for how long: a transmission is dropped by then, or its
	// console is gone.
	mostUnheard    = 4
	longestUnheard = 5 * time.Minute
)

// decided keeps a decision to go back to until word of it comes. Traffic is
// called several times a minute, and an instruction makes room only for another
// one: forgotten, it could not be put back when it goes out of date.
func (s *State) decided(decision radarDecision) {
	s.Unheard = slices.DeleteFunc(slices.Clone(s.Unheard), func(d radarDecision) bool {
		// No word came of it, and none will.
		return decision.At.Sub(d.At) > longestUnheard
	})
	alike := func(d radarDecision) bool { return d.Instructs == decision.Instructs }
	kept := 0
	for _, d := range s.Unheard {
		if alike(d) {
			kept++
		}
	}
	if kept >= mostUnheard {
		oldest := slices.IndexFunc(s.Unheard, alike)
		s.Unheard = slices.Delete(s.Unheard, oldest, oldest+1)
	}
	s.Unheard = append(s.Unheard, decision)
	if decision.Instructs {
		s.OwedSince = time.Time{}
	}
}

// lastInstructed reports that nothing decided after an instruction, and still to
// be heard, instructs the aircraft. What took the first one's place in line would
// be said before it.
func (s *State) lastInstructed(decision radarDecision) bool {
	return (s.Answered == nil || !s.Answered.At.After(decision.At)) &&
		!slices.ContainsFunc(s.Unheard, func(d radarDecision) bool { return d.Instructs && d.At.After(decision.At) })
}

// unsettled is a decision that no word has come of yet.
func (s *State) unsettled(id string) (radarDecision, bool) {
	if s.Answered != nil && s.Answered.ID == id {
		return *s.Answered, true
	}
	at := slices.IndexFunc(s.Unheard, func(d radarDecision) bool { return d.ID == id })
	if at < 0 {
		return radarDecision{}, false
	}
	return s.Unheard[at], true
}

// settle forgets a decision that word has come of, and hands it back.
func (s *State) settle(id string) (radarDecision, bool) {
	if s.Answered != nil && s.Answered.ID == id {
		answer := *s.Answered
		s.Answered = nil
		return answer, true
	}
	at := slices.IndexFunc(s.Unheard, func(d radarDecision) bool { return d.ID == id })
	if at < 0 {
		return radarDecision{}, false
	}
	decision := s.Unheard[at]
	s.Unheard = slices.Delete(slices.Clone(s.Unheard), at, at+1)
	return decision, true
}

// unsay puts the record back as it was before a decision nobody heard. What the
// aircraft was told is put back only while nothing newer has been said: a pilot
// may have asked for something in the meantime, and been given it.
func (s *State) unsay(gone unsaid) {
	id := gone.ID
	decision, found := s.settle(id)
	if !found {
		return
	}
	before := decision.Before
	s.AltimeterGiven = before.Altimeter
	stands := func(now, then string) bool { return now == id || now == then }
	// The approach clearance removes the heading it was given from, so there
	// is no assignment on record to compare (eventApproachCleared).
	heading := stands(assignmentID(s.Assigned), assignmentID(before.Assigned)) || s.Assigned == nil && clearanceID(s.Approach) == id
	// A climb that ended the approach leaves no clearance on record, but a
	// pilot who never heard it is still flying the approach.
	cancelled := s.Approach == nil && assignmentID(s.Assigned) == id
	if decision.Instructs && heading && (cancelled || stands(clearanceID(s.Approach), clearanceID(before.Approach))) {
		if s.Assigned == nil || assignmentID(s.Assigned) != assignmentID(before.Assigned) {
			s.Assigned = before.Assigned
		}
		if s.Approach == nil || clearanceID(s.Approach) != clearanceID(before.Approach) {
			// The same clearance is left as it is: it may have been heard, or read
			// back, since the decision.
			s.Approach = before.Approach
		}
		s.Vectoring, s.Cancelled = before.Vectoring, before.Cancelled
		s.Withdrawn, s.Resaid = before.Withdrawn, before.Resaid
		s.WantedFt, s.WantedOverGround = before.WantedFt, before.OverGround
		s.SpeedKts, s.SpeedAt = before.SpeedKts, before.SpeedAt
		s.BrokenOff, s.MissedPending = before.BrokenOff, before.MissedPending
		// The pilot may have reported the field while the decision waited.
		s.FieldInSight = s.FieldInSight || before.FieldInSight
		if !gone.Unplayed {
			s.OwedSince = decision.Since
		}
	} else if decision.Instructs && clearanceID(s.Approach) == id {
		s.unclear(decision)
	} else if decision.Instructs && s.Approach == nil && s.Assigned != nil {
		s.workedAs(decision.takenFrom(s.worked()))
	}
	if decision.Instructs {
		s.takenFromLater(decision)
	}
	if before.OffArrival && s.Vectoring == nil && s.Approach == nil {
		// The first vectors after a change of runway, never heard: it still has no
		// arrival to fly, and is owed them however far out it is (startNM).
		s.OffArrival = true
	}
	if gone.Unplayed && decision.UrgentTrack != "" {
		s.alertUnplayed(decision)
		return
	}
	if !decision.Calls {
		return
	}
	s.AlertedTracks, s.UrgentTracks = slices.Clone(before.AlertedTracks), slices.Clone(before.UrgentTracks)
	s.AlertedAt, s.ClimbedAt = before.AlertedAt, before.ClimbedAt
	if s.TurnedAt.Equal(decision.At) {
		s.TurnedAt, s.TurnsAway = before.TurnedAt, before.TurnsAway
	}
	s.CalledTracks, s.TrafficCalled = slices.Clone(before.CalledTracks), before.TrafficCalled
}

// takenFrom is a record with newer instructions on it, less what is there only because
// of one nobody heard. A newer assignment carries on the level, the speed and the
// vectors it does not change, so an instruction that was dropped would stand as given,
// and never be given again. What a newer one said itself stands.
func (d *radarDecision) takenFrom(now worked) worked {
	before := d.Before
	if now.SpeedAt.Equal(d.At) || d.SpeedResumed && now.SpeedKts == 0 {
		// The speed it gave, or the one it ended.
		now.SpeedKts, now.SpeedAt = before.SpeedKts, before.SpeedAt
	}
	if now.Assigned == nil {
		return now
	}
	var had Assignment
	if before.Assigned != nil {
		had = *before.Assigned
	}
	if now.Assigned.ID == d.ID {
		now.Assigned, now.Vectoring = before.Assigned, before.Vectoring
		now.WantedFt, now.OverGround = before.WantedFt, before.OverGround
		return now
	}
	assigned := *now.Assigned
	if assigned.LevelKept && assigned.AltitudeFt == d.AltitudeFt && assigned.AltitudeFt != had.AltitudeFt {
		assigned.AltitudeFt = had.AltitudeFt
		if now.WantedFt == 0 {
			now.WantedFt, now.OverGround = before.WantedFt, before.OverGround
		}
	}
	turned := d.HeadingTrueDeg != 0 && d.HeadingTrueDeg != had.HeadingTrueDeg
	if turned && (assigned.HeadingTrueDeg == 0 || assigned.HeadingTrueDeg == d.HeadingTrueDeg) {
		// No heading since, so it is on the vectors it was on before. Vectors ended
		// since, by a change of runway, are not put back.
		if assigned.HeadingTrueDeg != 0 {
			assigned.HeadingDeg, assigned.HeadingTrueDeg, assigned.Orbit = had.HeadingDeg, had.HeadingTrueDeg, false
		}
		if now.Vectoring != nil {
			now.Vectoring = before.Vectoring
		}
	}
	now.Assigned = &assigned
	return now
}

// takenFromLater takes an instruction nobody heard out of what later ones go back to.
// Dropped in their turn, they would put it on record again.
func (s *State) takenFromLater(gone radarDecision) {
	s.Unheard = slices.Clone(s.Unheard)
	for i := range s.Unheard {
		if s.Unheard[i].At.After(gone.At) && s.Unheard[i].Before.Approach == nil {
			s.Unheard[i].Before = gone.takenFrom(s.Unheard[i].Before)
		}
	}
	if s.Answered != nil && s.Answered.At.After(gone.At) && s.Answered.Before.Approach == nil {
		answer := *s.Answered
		answer.Before = gone.takenFrom(answer.Before)
		s.Answered = &answer
	}
}

// workedAs puts on record the instructions of one worked out by takenFrom.
func (s *State) workedAs(now worked) {
	s.Assigned, s.Vectoring = now.Assigned, now.Vectoring
	s.WantedFt, s.WantedOverGround = now.WantedFt, now.OverGround
	s.SpeedKts, s.SpeedAt = now.SpeedKts, now.SpeedAt
}

// unclear takes back an approach clearance never heard that something else was
// said after, such as a level for traffic. What was said since stands, on the
// vectors the aircraft is still flying.
func (s *State) unclear(decision radarDecision) {
	before := decision.Before
	s.Approach, s.Vectoring = before.Approach, before.Vectoring
	if s.Assigned != nil && before.Assigned != nil && s.Assigned.HeadingDeg == 0 && !before.Assigned.Orbit {
		assigned := *s.Assigned
		assigned.HeadingDeg, assigned.HeadingTrueDeg = before.Assigned.HeadingDeg, before.Assigned.HeadingTrueDeg
		s.Assigned = &assigned
	}
	s.Unheard = slices.Clone(s.Unheard)
	for i := range s.Unheard {
		// Decided while it was on record. Taken back in turn, they would put it
		// there again.
		if since := &s.Unheard[i].Before; clearanceID(since.Approach) == decision.ID {
			since.Approach, since.Vectoring = before.Approach, before.Vectoring
			if since.Assigned == nil {
				since.Assigned = before.Assigned
			}
		}
	}
}

func assignmentID(assigned *Assignment) string {
	if assigned == nil {
		return ""
	}
	return assigned.ID
}

func clearanceID(clearance *Clearance) string {
	if clearance == nil {
		return ""
	}
	return clearance.ID
}
