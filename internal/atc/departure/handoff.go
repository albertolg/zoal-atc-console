package departure

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handoff sends the aircraft on when it has left this controller's airspace, or
// is about to. The published boundary decides, not phase of flight or distance
// from the field: nextPosition says who works the sky the aircraft belongs in.
func (m *Module) handoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || m.airspace == nil {
		return contract.Outcome{}, false, nil
	}
	if alertUnanswered(state, input) {
		// An unacknowledged safety alert holds the handoff: its readback and
		// its reminder belong on this frequency.
		return contract.Outcome{}, false, nil
	}
	next, found := m.nextPosition(ctx, state, input)
	if !found {
		return contract.Outcome{}, false, nil
	}
	if next.FrequencyHz == input.Station.FrequencyHz {
		if ownReadbackPending(state, input) {
			// A silent handoff on this channel tells the pilot nothing, so they
			// would read back to a controller that never gave the instruction.
			// A handoff said aloud does not wait, because "contact" is then the
			// instruction read back.
			return contract.Outcome{}, false, nil
		}
		// The centre this seat is worked from: one controller on one channel
		// (routing binds a field's Departure to the centre over a field that
		// publishes none). The pilot needs to hear nothing.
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
			// Cleared to its field, so its vector is over.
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
// works the sky it has entered or is about to, or, at the top of what this
// position can give, whoever works the level above. It also answers an offer
// made to this position (handoff_offer.go).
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
			// Another airport's terminal controller: the aircraft has left this
			// one's sky.
			break
		}
		// Still inside the terminal area this position works. An aircraft
		// levelled at the ceiling this position assigns never leaves that area
		// on its own, so stillHere also checks whether it has anywhere left to
		// climb.
		return m.stillHere(ctx, state, input)
	case contract.RoleTower, contract.RoleGround, contract.RoleDelivery:
		// A tower's surface area contains every aircraft climbing out of it, so
		// for the first few miles the smallest volume over a departure is the
		// tower's that just handed it over. A departure is handed onward, never
		// back to a position it has already left.
		return contract.StationView{}, false
	}
	if m.ownSkyAt(ctx, input, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL) {
		// Somebody else's volume is the smallest here, and this position's own
		// still contains the aircraft. Airspace is delegated to one controller
		// at a time and an aircraft is handed off before it enters the next
		// one's (FAA JO 7110.65 2-1-14, 5-4-5), so overlapping files are not a
		// boundary.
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
// about to enter, handed the aircraft before it gets there.
//
// Radio communications are transferred before an aircraft enters the receiving
// controller's area of jurisdiction (FAA JO 7110.65 2-1-17a), and the handoff
// is completed before it enters the airspace delegated to them (5-4-5a).
//
// The aircraft is projected one and two minutes along its heading at its
// groundspeed, each at the level it will have reached climbing toward what it
// was assigned. Both points have to name the same centre outside this
// position's own sky, so a thin slice of somebody's volume is not a handoff. An
// aircraft above its assigned level is projected level rather than descending
// toward it.
//
// Where nobody knows the level it is going to, it has to be leaving both held at
// the height it is at and climbing. A terminal area's floor rises away from the
// field, so an aircraft just off the runway, held at its height, always looks as if
// it is leaving under it. It is then handed on by being outside (nextPosition). Its
// own rate does not decide it: a rate can be unreported, or still zero.
func (m *Module) leavingAhead(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	assigned := assignedAltitude(state)
	next, leaving := m.leavingToward(ctx, input, float64(assigned))
	if leaving && assigned <= 0 {
		_, leaving = m.leavingToward(ctx, input, altitudeCeilingFt)
	}
	return next, leaving
}

// leavingToward is leavingAhead for an aircraft climbing toward a level, or held at
// its height where it is not below it.
func (m *Module) leavingToward(ctx context.Context, input contract.Input, targetFt float64) (contract.StationView, bool) {
	ownship := input.World.Ownship
	if ownship.OnGround || ownship.GroundspeedKts <= 0 {
		return contract.StationView{}, false
	}
	var ahead contract.StationView
	for i, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		level := ownship.AltitudeFtMSL
		if targetFt > level {
			level = contract.LevelAfter(level, targetFt, lead)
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
// to: the one whose sky it is about to fly into rather than the one overhead.
//
// The two differ where a terminal area sits near a boundary between centres. A
// terminal controller hands the aircraft to the sector it is entering (FAA JO
// 7110.65 5-4-5), which saves the pilot a second frequency change moments
// later.
//
// The aircraft is projected one and two minutes along its heading, at the level
// it is being handed over for, and both points have to name the same other
// centre. Anything less certain leaves the handoff with the centre overhead,
// which costs at most one more transmission.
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
// before this position counts it as having got there. A thousand feet, because
// climb rate falls off in the last of it and the handoff should come before the
// aircraft has levelled and is waiting. It is about what a handoff takes on a
// quiet channel, and levelsDuringHandoff starts one sooner on a busy one.
const topOfClimbMarginFt = 1000

// topOfClimb hands on an aircraft that has climbed as high as this position can
// take it and has further to go.
//
// The published boundary still decides, asked about the level the aircraft
// needs rather than the one it is at. Three things have to be true: the flight
// is going higher than this position assigned, the aircraft is reaching what it
// was assigned, and the level above is somebody else's. Reaching it is being
// within topOfClimbMarginFt of it or, for an aircraft with nothing left to
// separate it from, levelling before a handoff begun now would be over.
func (m *Module) topOfClimb(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	assigned := assignedAltitude(state)
	if assigned <= 0 {
		return contract.StationView{}, false
	}
	if m.goingTo(ctx, state, input) <= assigned {
		// Nothing outstanding: the aircraft has the level it is going to, and
		// leaving this airspace laterally will hand it on.
		return contract.StationView{}, false
	}
	ownship := input.World.Ownship
	near := ownship.AltitudeFtMSL >= float64(assigned-topOfClimbMarginFt)
	if !near && !levelsDuringHandoff(state, ownship, assigned) {
		return contract.StationView{}, false
	}
	above, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, float64(assigned+levelStepFt))
	if err != nil || !found || above.FrequencyHz == 0 || above.ID == input.Station.ID {
		return contract.StationView{}, false
	}
	if m.worksTheTerminalArea(ctx, input, above, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(assigned+levelStepFt)) {
		// The level above is this terminal area's too, so there is nothing to
		// hand on for.
		return contract.StationView{}, false
	}
	next := m.centreAhead(ctx, input, above, float64(assigned+levelStepFt))
	if !near && (next.Role != contract.RoleCenter || !m.nothingToSeparate(ctx, state, input, assigned)) {
		// Sooner only to a centre, which takes an aircraft still inside this
		// position's sky. Another position may refuse it, and is then not asked
		// again until after it has levelled (contract.HandoffRefusalHold).
		return contract.StationView{}, false
	}
	return next, true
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
