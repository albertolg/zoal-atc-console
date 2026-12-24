package departure

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handoff sends the aircraft on when it has left this controller's airspace.
//
// The boundary is the published one: the smallest volume containing the
// aircraft is the controller working it, and when that stops being this
// position, the aircraft belongs to whoever it now is. Nothing here reads phase
// of flight or distance from the field to decide it.
func (m *Module) handoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || m.airspace == nil {
		return contract.Outcome{}, false, nil
	}
	if alertUnanswered(state, input) {
		// A safety alert's turn the pilot has not acknowledged is not handed
		// to somebody else. Into Toronto "turn left heading two seven zero
		// immediately" was followed six seconds later by "contact Toronto
		// Center", and its readback reminder went out on a frequency the
		// pilot had already left (P42).
		return contract.Outcome{}, false, nil
	}
	next, found := m.nextPosition(ctx, state, input)
	if !found {
		return contract.Outcome{}, false, nil
	}
	if next.FrequencyHz == input.Station.FrequencyHz {
		if ownReadbackPending(state, input) {
			// A silent handoff on this channel tells the pilot nothing, and
			// a pilot reads back to whoever said it. Out of Thunder Bay
			// ACA4418 was told "proceed direct LESIS, resume the LESIS four
			// departure" and handed to the centre in the same breath; the
			// readback went to Winnipeg Center, which had said no such
			// thing, and got "say again" four times. Handed on aloud, the
			// "contact" is the instruction the pilot reads back.
			return contract.Outcome{}, false, nil
		}
		// The centre this seat is worked from: one controller on one channel
		// (routing binds a field's Departure to the centre over a field that
		// publishes none). The aircraft is theirs already, and the pilot hears
		// nothing.
		outcome, err := m.transferTo(rec, state, input, next, nil)
		return outcome, true, err
	}
	words := contactWords(input.Flight.Callsign, spokenPosition(next), next.FrequencyHz, m.standard(ctx, input))
	if outcome, handled, proceed, err := m.offerFirst(rec, state, input, next, words); !proceed {
		return outcome, handled, err
	}
	outcome, err := m.transferTo(rec, state, input, next, words)
	return outcome, true, err
}

// transferTo is the handoff itself: the record, the coordination that tells
// the next position the aircraft is theirs, and "contact".
func (m *Module) transferTo(rec *recorder, state State, input contract.Input, next contract.StationView, words contract.Words) (contract.Outcome, error) {
	said := contract.PhraseOf(words)
	rec.Add(eventHandedOff, handedOff{To: next.Role, Station: next.ID, FrequencyHz: next.FrequencyHz, Words: said.Text, Said: said.Said})
	handed := handoff{
		Callsign: input.Flight.Callsign, Runway: state.DepartureRunway,
		AltitudeFt: assignedAltitude(state), HeadingDeg: vectorHeading(state), Toward: vectorToward(state),
		SameChannel: next.FrequencyHz == input.Station.FrequencyHz,
	}
	if state.Emergency != nil {
		handed.Emergency, handed.Problem = state.Emergency.Label(), state.Emergency.Problem
		handed.EmergencyAirport = state.Emergency.Airport
		if diverting(state) {
			// Cleared to its field: the vector it was on is over.
			handed.HeadingDeg, handed.Toward = 0, ""
		}
	}
	rec.coordinate(coordinationHandoff, next.Role, next.ID, handed)
	if words == nil {
		return rec.Silent("departure_handed_to_the_centre_on_this_channel")
	}
	return rec.instruct(input, contract.CategoryInstruction, words,
		contract.ContactElements(next.ID, next.FrequencyHz, input.Station.FrequencyHz))
}

// nextPosition is who this position would hand the aircraft to now: whoever
// works the sky it has left this position's for, or — at the top of what this
// position can give — whoever works the level above. It is also the question
// an offer made to this position is answered with (handoff_offer.go).
func (m *Module) nextPosition(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.StationView{}, false
	}
	next, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL)
	if err != nil || !found || next.FrequencyHz == 0 {
		return contract.StationView{}, false
	}
	if next.ID == input.Station.ID {
		return m.stillHere(ctx, state, input)
	}
	switch next.Role {
	case contract.RoleDeparture, contract.RoleApproach:
		if !m.worksTheTerminalArea(ctx, input, next, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL) {
			// Another airport's terminal controller: the aircraft has left
			// this one's sky and is handed to whoever's it is in (P44).
			break
		}
		// Still inside the terminal area this position works — and that is
		// where an aircraft that flew exactly what it was told to stays
		// forever, unless somebody notices it has nowhere left to climb.
		//
		// The ceiling this position assigns is the top of its own airspace, and
		// the handoff above asks whether the aircraft has left that airspace.
		// Those two rules together are a trap: an aircraft levelled at twelve
		// thousand over Ottawa is at the top of the terminal area and therefore
		// still inside it, so it is never handed on, and it sits there with
		// FL320 on its strip and a controller who has nothing more to give it.
		// Which is what a live flight did.
		return m.stillHere(ctx, state, input)
	case contract.RoleTower, contract.RoleGround, contract.RoleDelivery:
		// A tower's surface area contains every aircraft climbing out of it, so
		// for the first few miles the smallest volume over a departing aircraft
		// is the tower's — which is the position that handed it over seconds
		// ago. Sending it back is a loop, and it was observed as one: radar
		// contact two miles east, and six seconds later "contact Tower".
		//
		// This is not a reading of phase of flight. It is that a departure is
		// handed onward to whoever works the sky it is climbing into, and the
		// positions it has already left are not that, whatever volume they
		// happen to enclose.
		return contract.StationView{}, false
	}
	if m.ownSkyAt(ctx, input, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL) {
		// Somebody else's volume is the smallest here, and this position's own
		// still contains the aircraft. Airspace is delegated to one controller
		// at a time and an aircraft is handed off before it enters the next
		// one's (FAA JO 7110.65 2-1-14, 5-4-5), so overlapping files are not a
		// boundary. Out of Incheon at 9,650 feet Seoul Departure handed AC21 to
		// Osan Approach inside its own sky, and Osan handed it straight back.
		return m.stillHere(ctx, state, input)
	}
	return m.centreAhead(ctx, input, next, ownship.AltitudeFtMSL), true
}

// stillHere is who an aircraft still inside this position's airspace is handed
// to anyway: at the top of what this position can give (topOfClimb), or a
// minute before it crosses into a centre's sky (leavingAhead).
func (m *Module) stillHere(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	if next, top := m.topOfClimb(ctx, state, input); top {
		return next, true
	}
	return m.leavingAhead(ctx, state, input)
}

// leavingAhead is the centre whose sky an aircraft still in this position's is
// about to enter, handed the aircraft before it gets there (P52).
//
// Radio communications are transferred before an aircraft enters the
// receiving controller's area of jurisdiction (FAA JO 7110.65 2-1-17a), and
// the handoff is completed before it enters the airspace delegated to them
// (5-4-5a). Departure used to hand on only once the aircraft was outside,
// which is after both, and every observation from then on is the next
// controller's: a pilot who has not been told where to go by then is told by
// nobody. Center asks this question of itself already (center.ahead), and it
// is asked here the same way.
//
// One and two minutes along the heading at its groundspeed, each at the level
// it will have reached by then climbing toward what it was assigned, and both
// points have to name the same centre outside this position's own sky. So a
// thin slice of somebody's volume is not a handoff, an aircraft levelling at
// this position's ceiling is topOfClimb's, and an aircraft above what it was
// assigned is projected level rather than descending toward it.
func (m *Module) leavingAhead(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	ownship := input.World.Ownship
	if ownship.OnGround || ownship.GroundspeedKts <= 0 {
		return contract.StationView{}, false
	}
	target := float64(assignedAltitude(state))
	var ahead contract.StationView
	for i, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		level := ownship.AltitudeFtMSL
		if target > level {
			level = contract.LevelAfter(level, target, lead)
		}
		station, found, err := m.airspace.Controller(ctx, latitude, longitude, level)
		if err != nil || !found || station.FrequencyHz == 0 || station.ID == input.Station.ID ||
			(station.Role != contract.RoleCenter && station.Role != contract.RoleOceanic) ||
			(i > 0 && station.ID != ahead.ID) ||
			m.ownSkyAt(ctx, input, latitude, longitude, level) {
			return contract.StationView{}, false
		}
		ahead = station
	}
	return ahead, true
}

// centreAhead is the centre an aircraft handed to a centre should be talking
// to, which is the one whose sky it is about to fly into rather than the one
// over its head as it leaves.
//
// The two differ wherever a terminal area sits near a boundary between
// centres, and Ottawa is one. AC21 left Ottawa westbound under Montreal
// Centre's sky with the Toronto boundary three miles ahead: Departure sent it
// to Montreal, Montreal said "radar contact" and nothing else, and sixty
// seconds later sent it to Toronto. A terminal controller hands the aircraft
// to the sector it is entering (FAA JO 7110.65 5-4-5: transfer communications
// before the aircraft enters the receiving controller's airspace), which is
// the question the centres already ask about each other.
//
// Asked the way they ask it: where the aircraft will be one and two minutes on
// along its heading, at the level it is being handed over for, and both answers
// have to name the same other centre. Anything less certain — a thin slice of
// somebody's sky, a terminal area, nothing published — leaves the handoff with
// the centre overhead, which is never wrong, only one transmission longer.
func (m *Module) centreAhead(ctx context.Context, input contract.Input, next contract.StationView, altitudeFt float64) contract.StationView {
	if next.Role != contract.RoleCenter && next.Role != contract.RoleOceanic {
		return next
	}
	ownship := input.World.Ownship
	if ownship.GroundspeedKts <= 0 {
		return next
	}
	var ahead contract.StationView
	for i, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		station, found, err := m.airspace.Controller(ctx, latitude, longitude, altitudeFt)
		if err != nil || !found || station.FrequencyHz == 0 ||
			station.ID == next.ID || station.ID == input.Station.ID ||
			(station.Role != contract.RoleCenter && station.Role != contract.RoleOceanic) ||
			(i > 0 && station.ID != ahead.ID) {
			return next
		}
		ahead = station
	}
	return ahead
}

// handoffLead is how far along its heading Departure looks for the centre an
// aircraft is about to enter: a minute, confirmed by the sky a minute after.
var handoffLead = []time.Duration{time.Minute, 2 * time.Minute}

// topOfClimbMarginFt is how near its assigned level an aircraft has to be
// before this position counts it as having got there.
//
// A thousand feet, because an aircraft levelling off is doing three hundred
// feet a minute in the last of it and the handoff wants to happen while the
// pilot still has something to do about it, not after they have been sitting
// level wondering who to call.
const topOfClimbMarginFt = 1000

// topOfClimb hands on an aircraft that has climbed as high as this position can
// take it and has further to go.
//
// It is still the published boundary that decides, and it is still not a
// reading of phase of flight. The question is just asked about the level the
// aircraft needs rather than only the one it is at: an aeroplane at the top of
// this airspace with a cruise above it belongs to whoever owns the sky it has
// to climb into, and this position is holding it down by keeping it.
//
// Three things have to be true and each of them is a fact rather than a guess.
// The strip says the flight is going higher than this position assigned. The
// aircraft has actually got to what it was assigned. And the level above is
// somebody else's, which is the same boundary question asked one step up.
func (m *Module) topOfClimb(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	assigned := assignedAltitude(state)
	if assigned <= 0 {
		return contract.StationView{}, false
	}
	if m.goingTo(ctx, state, input) <= assigned {
		// Nothing outstanding. The aircraft has the level it is going to, and
		// leaving this airspace laterally is what will hand it on.
		return contract.StationView{}, false
	}
	if input.World.Ownship.AltitudeFtMSL < float64(assigned-topOfClimbMarginFt) {
		// Still climbing to it. Whoever takes this aircraft next should take it
		// at the top, not halfway up.
		return contract.StationView{}, false
	}

	ownship := input.World.Ownship
	above, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, float64(assigned+levelStepFt))
	if err != nil || !found || above.FrequencyHz == 0 || above.ID == input.Station.ID {
		return contract.StationView{}, false
	}
	if m.worksTheTerminalArea(ctx, input, above, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(assigned+levelStepFt)) {
		// The level above is this terminal area's too, so the ceiling walk
		// would have given it. Nothing to hand on for.
		return contract.StationView{}, false
	}
	return m.centreAhead(ctx, input, above, float64(assigned+levelStepFt)), true
}

// alertHandoffWait bounds how long an unacknowledged alert holds a handoff.
const alertHandoffWait = time.Minute

// alertUnanswered is a safety alert's turn not yet read back, or a terrain
// alert the pilot has said nothing after, and recent.
func alertUnanswered(state State, input contract.Input) bool {
	if alert := state.TerrainAlert; alert != nil && !alert.Answered && input.Since().Sub(alert.At) < alertHandoffWait {
		return true
	}
	vector := state.Vector
	return vector != nil && vector.Alert && !vector.ReadBack && !vector.Direct &&
		input.Since().Sub(vector.Issued) < alertHandoffWait
}

// readbackHoldsHandoff bounds how long an unread instruction holds a handoff,
// as it does a centre's: long enough for a readback, not long enough to keep
// an aircraft past its boundary.
const readbackHoldsHandoff = 45 * time.Second

// ownReadbackPending is an instruction this position gave in the last
// readbackHoldsHandoff that has not been read back.
func ownReadbackPending(state State, input contract.Input) bool {
	recent := func(issued time.Time) bool {
		return !issued.IsZero() && input.Since().Sub(issued) < readbackHoldsHandoff
	}
	if climb := state.Climb; climb != nil && !climb.ReadBack && recent(climb.Issued) {
		return true
	}
	if vector := state.Vector; vector != nil && !vector.ReadBack && recent(vector.Issued) {
		return true
	}
	if speed := state.Speed; speed != nil && !speed.ReadBack && recent(speed.Issued) {
		return true
	}
	return false
}

// vectorHeading is the heading an aircraft is on where this position has it
// on a vector, for the position it is handed to.
func vectorHeading(state State) int {
	if state.Vector == nil || state.Vector.Direct {
		return 0
	}
	return state.Vector.HeadingDeg
}

func vectorToward(state State) string {
	if state.Vector == nil || state.Vector.Direct {
		return ""
	}
	return state.Vector.Toward
}
