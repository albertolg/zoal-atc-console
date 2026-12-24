package approach

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What this position says of its own accord is true for a while.
//
// Into Washington on 13 December the channel fell six minutes behind, and
// everything decided went on being said in turn: a base for where an aircraft
// had been six miles before, traffic that had long passed. Each was believed
// given the moment it was decided, so nothing better was worked out while it
// waited (A86). A controller who cannot get a word in does not save up a turn;
// they look again when the frequency is free and say what is right then.
//
// So a vector, a level, a speed and a traffic call decided from the radar
// carry the moment they stop being true (Transmission.StaleAt). One still
// waiting then is never said, and what this record believed because of it is
// put back as it was, so the next report decides again from where the aircraft
// is, in the place in line the first one had. An answer to a pilot, a handoff
// and a change of runway stay true, and are said however late.

const (
	// calledFor is how long traffic, an alert or the field stays where it was
	// called: at two hundred and fifty knots, three miles.
	calledFor = 45 * time.Second
	// vectoredFor is how long a heading, or the turn onto final, is right from
	// where the aircraft has got to.
	vectoredFor = 60 * time.Second
	// levelledFor is how long a level or a speed is, which depends less on
	// where the aircraft is.
	levelledFor = 90 * time.Second
	// unheardWindow is how long past its life an instruction waits for word of
	// what became of it before this position works the aircraft without it.
	unheardWindow = 15 * time.Second
)

const (
	eventRadarDecided = "approach.radar_decided"
	eventUnsaid       = "approach.unsaid"
)

// radarDecision is something said of this position's own accord and not yet
// heard, with the record as it was before it.
type radarDecision struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Since is when the first of the run it belongs to was decided. Instructs
	// is whether it told the aircraft to do anything, and Calls whether it
	// called traffic: what is put back is what it changed.
	Since     time.Time `json:"since"`
	Instructs bool      `json:"instructs,omitempty"`
	Calls     bool      `json:"calls,omitempty"`
	Before    worked    `json:"before"`
}

// worked is the part of the record a radar decision changes.
type worked struct {
	Assigned      *Assignment `json:"assigned,omitempty"`
	Approach      *Clearance  `json:"approach,omitempty"`
	Withdrawn     *Clearance  `json:"withdrawn,omitempty"`
	Resaid        uint8       `json:"resaid,omitempty"`
	Vectoring     *Vectoring  `json:"vectoring,omitempty"`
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
	CalledTracks  []string    `json:"calledTracks,omitempty"`
	TrafficCalled uint8       `json:"trafficCalled,omitempty"`
}

func (s *State) worked() worked {
	return worked{
		Assigned: s.Assigned, Approach: s.Approach, Withdrawn: s.Withdrawn, Resaid: s.Resaid, Vectoring: s.Vectoring,
		WantedFt: s.WantedFt, OverGround: s.WantedOverGround, SpeedKts: s.SpeedKts, SpeedAt: s.SpeedAt, BrokenOff: s.BrokenOff,
		MissedPending: s.MissedPending, FieldInSight: s.FieldInSight, Altimeter: s.AltimeterGiven,
		AlertedTracks: s.AlertedTracks, UrgentTracks: s.UrgentTracks, AlertedAt: s.AlertedAt,
		CalledTracks: s.CalledTracks, TrafficCalled: s.TrafficCalled,
	}
}

// maxUnplayed is how many instructions in a row are worked out again for a
// cockpit that did not hear them. After that its radio is not working, or the
// pilot is on another channel, and this position gives no more of its own
// accord until something has played there: the answer to the pilot's next call,
// or traffic (A88).
const maxUnplayed = 2

// goneBackOn reports a decision put back as it was because it was not heard.
// One dropped as out of date always is. One the cockpit did not play, or that
// was not sent to it, is where it told the aircraft to do something: a turn
// nobody heard was never given, and an aircraft left on its downwind with its
// base on record was never turned in (A88). An alert is not: what becomes of
// the traffic is looked at again by every report.
func goneBackOn(decision radarDecision, reason string) bool {
	return reason == contract.DeliveryStale || decision.Instructs && !decision.Calls
}

// unsaid is a transmission that never went out, and the level the aircraft is
// left with, for the shared record.
type unsaid struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Unplayed is one that went out and was not heard: its turn on the channel
	// is spent, and what replaces it waits its own.
	Unplayed bool `json:"unplayed,omitempty"`
}

// perishable gives what observe decided to say the life its words have, and
// keeps the record as it was, to go back to if they are never said.
func perishable(state State, input contract.Input, outcome contract.Outcome) (contract.Outcome, error) {
	life, instructs := lifeOf(state, outcome)
	if life == 0 {
		return outcome, nil
	}
	decision := radarDecision{
		ID: outcome.Transmission.ID, At: input.Since(), Since: input.Since(), Instructs: instructs, Before: state.worked(),
	}
	for _, event := range outcome.Events {
		decision.Calls = decision.Calls || event.Kind == eventTrafficCalled || event.Kind == eventSafetyAlert
	}
	outcome.Transmission.StaleAt = input.Since().Add(life)
	if instructs && !state.OwedSince.IsZero() {
		decision.Since = state.OwedSince
		outcome.Transmission.OwedSince = state.OwedSince
	}
	event, err := contract.Event(eventRadarDecided, decision)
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
		case eventApproachCleared:
			if state.Vectoring == nil {
				// A clearance with no turn in it: true wherever the aircraft
				// has got to.
				return 0, false
			}
			life, instructs = vectoredFor, true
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

// waitingToBeSaid reports the last instruction given of this position's own accord
// still neither played nor dropped, inside the time it takes to be one of them.
func waitingToBeSaid(state State, input contract.Input) bool {
	return state.Assigned != nil && !state.Assigned.Heard && !state.Assigned.ReadBack &&
		slices.ContainsFunc(state.Unheard, func(d radarDecision) bool { return d.ID == state.Assigned.ID }) &&
		input.Since().Sub(state.Assigned.At) < vectoredFor+unheardWindow
}

const (
	// mostUnheard bounds what is kept to go back to, and longestUnheard for
	// how long: a transmission is dropped by then, or its console is gone.
	mostUnheard    = 4
	longestUnheard = 5 * time.Minute
)

// decided keeps a decision to go back to until word of it comes.
func (s *State) decided(decision radarDecision) {
	s.Unheard = slices.DeleteFunc(slices.Clone(s.Unheard), func(d radarDecision) bool {
		// No word ever came of it, and none will.
		return decision.At.Sub(d.At) > longestUnheard
	})
	if len(s.Unheard) >= mostUnheard {
		s.Unheard = slices.Clone(s.Unheard[1:])
	}
	s.Unheard = append(s.Unheard, decision)
	if decision.Instructs {
		s.OwedSince = time.Time{}
	}
}

// settle forgets a decision that word has come of, and hands it back.
func (s *State) settle(id string) (radarDecision, bool) {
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
	// The turn onto final ends the heading it was given from, so there is none
	// on record while its clearance is (eventApproachCleared).
	heading := stands(assignmentID(s.Assigned), assignmentID(before.Assigned)) || s.Assigned == nil && clearanceID(s.Approach) == id
	// And a climb that ended the approach leaves none: the pilot who never heard
	// it is still flying the one it had.
	cancelled := s.Approach == nil && assignmentID(s.Assigned) == id
	if decision.Instructs && heading && (cancelled || stands(clearanceID(s.Approach), clearanceID(before.Approach))) {
		s.Assigned, s.Approach, s.Vectoring = before.Assigned, before.Approach, before.Vectoring
		s.Withdrawn, s.Resaid = before.Withdrawn, before.Resaid
		s.WantedFt, s.WantedOverGround = before.WantedFt, before.OverGround
		s.SpeedKts, s.SpeedAt = before.SpeedKts, before.SpeedAt
		s.BrokenOff, s.MissedPending = before.BrokenOff, before.MissedPending
		// The field reported while it waited is still in sight.
		s.FieldInSight = s.FieldInSight || before.FieldInSight
		if !gone.Unplayed {
			s.OwedSince = decision.Since
		}
	}
	if !decision.Calls {
		return
	}
	s.AlertedTracks, s.UrgentTracks = slices.Clone(before.AlertedTracks), slices.Clone(before.UrgentTracks)
	s.AlertedAt = before.AlertedAt
	s.CalledTracks, s.TrafficCalled = slices.Clone(before.CalledTracks), before.TrafficCalled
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
