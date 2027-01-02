package center

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// coordinationHandoff is Center passing an aircraft on. What arrives from
// Departure, Approach and the centres beside this one is recorded rather than
// answered: an aircraft is this position's because it is in this position's
// airspace.
const coordinationHandoff = "center.handoff"

type handoff struct {
	Callsign   string `json:"callsign,omitempty"`
	Runway     string `json:"runway,omitempty"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Lowered is Assignment.Lowered for the level handed on, for the next
	// centre. Additive and optional to a receiver.
	Lowered bool `json:"lowered,omitempty"`
	// Emergency is "distress" or "urgency" for an aircraft in one, and
	// Problem what the pilot said is wrong, so the position taking it gives it
	// priority without asking again.
	Emergency string `json:"emergency,omitempty"`
	Problem   string `json:"problem,omitempty"`
	// EmergencyAirport is where it is going to land, once known.
	EmergencyAirport string `json:"emergencyAirport,omitempty"`
	// What the next centre has to be told, because it keeps its own memory of
	// the flight (docs/architecture/positions.md): who is handing it over, the
	// arrival it is on and whether it was told to descend via it, the direct it
	// was given, and the vector it is on. All are additive and optional to a
	// receiver.
	FromStation string `json:"fromStation,omitempty"`
	// SameChannel is a handoff between positions that share a channel and a
	// controller, so the receiver has the aircraft identified already.
	SameChannel       bool   `json:"sameChannel,omitempty"`
	Arrival           string `json:"arrival,omitempty"`
	ArrivalTransition string `json:"arrivalTransition,omitempty"`
	ArrivalVia        string `json:"arrivalVia,omitempty"`
	DescendVia        bool   `json:"descendVia,omitempty"`
	DescendViaFt      int    `json:"descendViaFt,omitempty"`
	DescendViaLanding string `json:"descendViaLanding,omitempty"`
	Direct            string `json:"direct,omitempty"`
	HeadingDeg        int    `json:"headingDeg,omitempty"`
	Toward            string `json:"toward,omitempty"`
}

// handoffOf is the handoff this position sends: what the pilot has been
// given here, for the controller taking the aircraft.
func handoffOf(state State, input contract.Input, altitudeFt int) handoff {
	sent := handoff{
		Callsign: input.Flight.Callsign, AltitudeFt: altitudeFt,
		FromStation: input.Station.ID,
		Arrival:     state.Arrival, DescendVia: state.DescendVia,
		ArrivalTransition: state.ArrivalTransition, ArrivalVia: state.ArrivalVia,
		DescendViaFt: state.DescendViaFt, DescendViaLanding: state.DescendViaLanding,
		Direct: state.Direct,
	}
	sent.Lowered = loweredTo(state, altitudeFt)
	if state.OnVector != nil {
		sent.HeadingDeg, sent.Toward = state.OnVector.HeadingDeg, state.OnVector.Toward
	}
	if state.Emergency != nil {
		sent.Emergency, sent.Problem = state.Emergency.Label(), state.Emergency.Problem
		sent.EmergencyAirport = state.Emergency.Airport
	}
	return sent
}

// loweredTo reports a level the aircraft was brought down to
// (Assignment.Lowered).
func loweredTo(state State, altitudeFt int) bool {
	return state.Assigned != nil && state.Assigned.Lowered && state.Assigned.AltitudeFt == altitudeFt
}

// handOver transfers the aircraft: the record that this position handed it on,
// the coordination telling the receiver it is theirs, and "contact" said with
// the element a cockpit tunes from.
//
// All three are needed every time: without the coordination the receiver does
// not know, and without the element a console-flown aircraft stays on the old
// channel.
//
// Two transfers are written out where they are made. One is to this centre's
// own approach seat, which says nothing (toApproach). The other is of an
// aircraft in an emergency, whose contact is part of a longer transmission that
// owes no readback (emergency.go); it still sends all three.
func (m *Module) handOver(ctx context.Context, rec *recorder, state State, input contract.Input,
	to contract.StationView, contact contract.Phrase) (contract.Outcome, error) {

	rec.Add(eventHandedOff, handedOff{
		To: to.Role, Station: to.ID, From: input.Station.ID,
		FrequencyHz: to.FrequencyHz, Words: contact.Text, Said: contact.Said, At: input.Since(),
		ID: input.TransmissionID(),
	})
	rec.coordinate(coordinationHandoff, to.Role, to.ID,
		handoffOf(state, input, m.assignedAltitude(ctx, state, input)))
	return rec.instruct(input, contract.CategoryInstruction, contact.Words(),
		contract.ContactElements(to.ID, to.FrequencyHz, input.Station.FrequencyHz))
}

// handoff sends the aircraft on when the boundary says somebody else owns the
// sky it is in. Whoever that is: the next centre along, the terminal controller
// it is descending into, or the oceanic position at the edge of the radar.
func (m *Module) handoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.handedOnBy(input.Station.ID) || awaitingOwnReadback(state, input) {
		return contract.Outcome{}, false, nil
	}
	next, known := m.nextOwner(ctx, state, input)
	if !known {
		return contract.Outcome{}, false, nil
	}
	return m.sendOn(ctx, rec, state, input, next)
}

// nextOwner is the position the radar would hand this aircraft to now, if any:
// whoever owns the sky it is in, short of the cases where that owner is not
// the aircraft's next controller, and failing that the centre whose sky it is
// about to enter. It is also the question a handoff offer is answered with
// (handoff_offer.go), asked of the position as it would be once handed the
// aircraft.
func (m *Module) nextOwner(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	next, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if known && m.handedHereEarly(ctx, state, input, next) {
		return contract.StationView{}, false
	}
	if known && m.climbingOut(ctx, input, next) {
		// The terminal area this aircraft is climbing out of: it handed the
		// aircraft up, so the radar must not hand it back.
		known = false
	}
	if known && m.notThisArrivals(ctx, input, next) {
		// Another field's approach, from the centre's own levels: the arrival
		// stays here until its own approach takes it.
		known = false
	}
	if !known || mine(next, input) || next.FrequencyHz == 0 {
		next, known = m.ahead(ctx, state, input)
	}
	if !known {
		// Handed up rather than along: at the level it was given, the track
		// never leaves this position's sky.
		return m.handingUp(ctx, state, input)
	}
	if m.backSoon(ctx, state, input, next) {
		return contract.StationView{}, false
	}
	return next, true
}

// ahead is the centre whose sky the aircraft is about to enter, handed the
// aircraft before it gets there.
//
// A transfer of communications is completed prior to the aircraft entering the
// receiving controller's airspace (FAA JO 7110.65 5-4-5). Waiting until it is
// inside would mean no transfer at all: from then on every observation of it is
// addressed to the centre that owns that sky, and this position is never asked
// again.
//
// Two points along the track have to agree, so a thin slice of somebody else's
// sky the aircraft is climbing through is not a handoff. Only a
// centre-to-centre transfer is anticipated; the terminal area is still handed
// over when the aircraft descends into it.
//
// Each point is taken at the altitude the aircraft will have reached on the way
// to the level it was sent to, because the boundary between two centres can be
// a level rather than a line.
func (m *Module) ahead(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return contract.StationView{}, false
	}
	var next contract.StationView
	for i, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		station, found := m.ownerAt(ctx, input, latitude, longitude, m.levelAfter(ctx, state, input, lead))
		if !found || mine(station, input) || station.FrequencyHz == 0 ||
			(station.Role != contract.RoleCenter && station.Role != contract.RoleOceanic) ||
			(i > 0 && station.ID != next.ID) {
			return contract.StationView{}, false
		}
		next = station
	}
	return next, true
}

// handoffLead is how far ahead of the boundary a centre lets the aircraft go:
// a minute, confirmed by the sky a minute after that.
var handoffLead = []time.Duration{time.Minute, 2 * time.Minute}

// handedHereEarly is an aircraft whose sky is still owned by the position that
// handed it to this one, and whose track takes it into this one's.
//
// That is a transfer made before the boundary, as it should be (FAA JO 7110.65
// 5-4-5), and handing it back would loop.
func (m *Module) handedHereEarly(ctx context.Context, state State, input contract.Input, owner contract.StationView) bool {
	return owner.ID != "" && owner.ID == state.HandedFrom &&
		(m.entering(ctx, state, input) || m.climbsIntoMine(ctx, state, input))
}

// entering reports an aircraft whose track takes it into this position's sky
// within handoffLead.
func (m *Module) entering(ctx context.Context, state State, input contract.Input) bool {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return false
	}
	for _, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		if station, found := m.ownerAt(ctx, input, latitude, longitude, m.levelAfter(ctx, state, input, lead)); found && mine(station, input) {
			return true
		}
	}
	return false
}

// backSoon is an aircraft whose track brings it back into this position's
// sky within returnHorizon of where it is, out of another centre's.
//
// A centre does not transfer an aircraft for a few minutes across a corner of
// its neighbour's sky; it keeps it and the corner is coordinated. This applies
// only to a transfer to another centre or oceanic position. A terminal area the
// aircraft descends into is still handed over.
func (m *Module) backSoon(ctx context.Context, state State, input contract.Input, next contract.StationView) bool {
	if next.Role != contract.RoleCenter && next.Role != contract.RoleOceanic {
		return false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return false
	}
	for lead := returnStep; lead <= returnHorizon; lead += returnStep {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		if station, found := m.ownerAt(ctx, input, latitude, longitude, m.levelAfter(ctx, state, input, lead)); found && mine(station, input) {
			return true
		}
	}
	return false
}

// returnHorizon is how soon an aircraft must be back in this position's sky
// for its excursion into a neighbour's to be no transfer, looked at every
// returnStep along its track.
const (
	returnHorizon = 10 * time.Minute
	returnStep    = time.Minute
)

// levelAfter is the altitude the aircraft will be at after a while, changing
// level toward the one it was sent to at the rate separation assumes.
func (m *Module) levelAfter(ctx context.Context, state State, input contract.Input, elapsed time.Duration) float64 {
	current := input.World.Ownship.AltitudeFtMSL
	target := m.assignedAltitude(ctx, state, input)
	if target <= 0 {
		return current
	}
	return contract.LevelAfter(current, float64(target), elapsed)
}

// assignedAltitude is what this controller last put the aircraft at, falling
// back to the clearance it is flying under, and then to what the pilot said.
//
// The order is how sure each one is. A level this controller assigned is its
// own decision, and the strip is the record of the position that cleared the
// aircraft. What the pilot reported has been through a radio and a transcriber,
// so it is used only when nothing better is known, and only while the aircraft
// is flying to it (standing_level.go). Zero means not known.
func (m *Module) assignedAltitude(ctx context.Context, state State, input contract.Input) int {
	if state.DescendVia && state.DescendViaFt > 0 {
		// Descending via the arrival: the lowest altitude it publishes is
		// where the aircraft is going, whatever level was assigned before it.
		return state.DescendViaFt
	}
	if assigned := m.standing(ctx, state, input); assigned != nil {
		return assigned.AltitudeFt
	}
	if m.strips != nil {
		if strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID); err == nil &&
			onTheBoard && strip.AltitudeFt > 0 {
			return strip.AltitudeFt
		}
	}
	return reported(state, input.World.Ownship)
}

// toApproach hands an arrival to the terminal facility its destination
// publishes.
//
// It does not go by who owns the volume the aircraft is in: some fields have no
// terminal volume, and the arrival would skip its approach controller (see the
// note at the top of arrival.go).
func (m *Module) toApproach(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.handedOnBy(input.Station.ID) || m.stations == nil || awaitingOwnReadback(state, input) {
		return contract.Outcome{}, false, nil
	}
	_, field, _ := m.arrival(ctx, input)
	if diverting(state) && m.airports != nil {
		// In an emergency, where it said it is going to land.
		field, _, _ = m.airports.Airport(ctx, state.Emergency.Airport)
	}
	approach, reachable := m.arrivalPosition(ctx, input, field)
	if !reachable {
		return contract.Outcome{}, false, nil
	}
	if approach.FrequencyHz == input.Station.FrequencyHz {
		// This centre's own approach seat for the field: one controller on one
		// channel. The aircraft goes to the approach role, and nothing is said
		// to the pilot.
		rec.Add(eventHandedOff, handedOff{
			To: approach.Role, Station: approach.ID, From: input.Station.ID,
			FrequencyHz: approach.FrequencyHz, At: input.Since(),
		})
		handed := handoffOf(state, input, m.assignedAltitude(ctx, state, input))
		handed.SameChannel = true
		rec.coordinate(coordinationHandoff, approach.Role, approach.ID, handed)
		outcome, err := rec.Silent("center_arrival_to_its_own_approach_seat")
		return outcome, true, err
	}
	return m.sendOn(ctx, rec, state, input, approach)
}

// sendOn tells the pilot to contact to, once to has taken the aircraft where
// it is a radar position that is asked first. handled is false when to
// refused it, and this position carries on working the aircraft.
func (m *Module) sendOn(ctx context.Context, rec *recorder, state State, input contract.Input, to contract.StationView) (contract.Outcome, bool, error) {
	words := contactWords(input.Flight.Callsign, spokenPosition(m.calledAs(ctx, to)), to.FrequencyHz, input.Station.Standard())
	if outcome, handled, proceed, err := m.offerFirst(ctx, rec, state, input, to, words, false); !proceed {
		return outcome, handled, err
	}
	outcome, err := m.handOver(ctx, rec, state, input, to, contract.PhraseOf(words))
	return outcome, true, err
}

// arrivalPosition is the position that takes an aircraft into a field from
// here: its approach control once it is close enough, or its tower on final
// where the field has none. reachable is false until then.
func (m *Module) arrivalPosition(ctx context.Context, input contract.Input, field contract.Airport) (contract.StationView, bool) {
	if m.stations == nil || field.ICAO == "" || !within(input.World.Ownship, field, approachRangeNM) {
		return contract.StationView{}, false
	}
	approach, published := m.positionOf(ctx, contract.SectorQuery{Flight: input.Flight.ID, Facility: field.ICAO,
		Role: contract.RoleApproach, At: input.World.Ownship, Handoff: true})
	if published && approach.FrequencyHz != 0 && approach.ID != input.Station.ID {
		return approach, true
	}
	// No approach control: this centre is the approach controller, and the
	// arrival goes to the tower on final. The tower's own zone is too small to
	// wait for.
	tower, found := m.published(ctx, field.ICAO, contract.RoleTower, input)
	if !found || tower.FrequencyHz == 0 || !within(input.World.Ownship, field, towerRangeNM) {
		return contract.StationView{}, false
	}
	return tower, true
}

// frequencyChange is a pilot asking to be handed on. It is answered by the same
// decisions the radar makes, the arrival's approach control and then whoever
// owns the sky ahead, so the pilot is sent where this position would have sent
// them and no sooner. A pilot already told hears it again, and one asking early
// is told to stay.
func (m *Module) frequencyChange(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if state.handedOnBy(input.Station.ID) && state.Handoff != "" {
		return m.sayHandoffAgain(ctx, rec, state, input, false)
	}
	if outcome, handed, err := m.toApproach(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	if outcome, handed, err := m.handoff(ctx, rec, state, input); handed || err != nil {
		return outcome, err
	}
	return rec.speak(input, contract.CategoryAdvisory, remainThisFrequencyWords(input.Flight.Callsign))
}

// published is the position this console will answer on for a role at a field.
//
// Where the field does not say which position works the aircraft, it is the
// first one published, because routing resolves an inbound call to that one:
// the console staffs exactly one frequency per role per field.
func (m *Module) published(ctx context.Context, airportID string, role contract.Role, input contract.Input) (contract.StationView, bool) {
	return m.positionOf(ctx, contract.SectorQuery{Flight: input.Flight.ID, Facility: airportID, Role: role, At: input.World.Ownship})
}

// positionOf is published for a whole query, which a handoff marks as one.
func (m *Module) positionOf(ctx context.Context, query contract.SectorQuery) (contract.StationView, bool) {
	// The field's own answer first. A large destination splits approach across
	// several positions and publishes which part of its airspace each one
	// works.
	if station, found := contract.WorkingPosition(ctx, m.sectors, query); found {
		return station, true
	}
	positions := contract.PositionsFor(ctx, m.stations, query.Facility, query.Role)
	if len(positions) == 0 {
		return contract.StationView{}, false
	}
	return positions[0], true
}

// calledAs is a position with the name a pilot calls it by.
//
// A field may publish a position under a name that says which sector it works
// and not where it is: Vancouver's 133.1 is "Arrival Low Inner". A controller
// says "contact Vancouver Arrival": the field's city, then the kind of
// position. A name that already says where, such as "Toronto Terminal" or
// "MONTREAL", is kept.
func (m *Module) calledAs(ctx context.Context, station contract.StationView) contract.StationView {
	if m.airports == nil || !placeless(station.Name) || station.Facility == "" {
		return station
	}
	field, found, err := m.airports.Airport(ctx, station.Facility)
	if err != nil || !found {
		return station
	}
	if named := cityName(station.Name, field.City); named != "" {
		station.Name = named
	}
	return station
}

// Two centres, one record.
//
// Every centre works the same state for a flight, so each has to know which
// instructions are its own. A position hands an aircraft on only once what it
// has just said is read back, says nothing new once it has handed it on, and
// chases only its own instructions.

// readbackHoldsHandoff bounds how long an unread instruction holds a handoff.
const readbackHoldsHandoff = 45 * time.Second

// awaitingOwnReadback is an arrival clearance or crossing this position said
// moments ago and has not heard back.
func awaitingOwnReadback(state State, input contract.Input) bool {
	now := input.Since()
	if arrival := state.ArrivalClearance; arrival != nil && !arrival.ReadBack && !arrival.At.IsZero() &&
		now.Sub(arrival.At) < readbackHoldsHandoff {
		return true
	}
	if assigned := state.Assigned; assigned != nil && !assigned.ReadBack && !assigned.At.IsZero() &&
		now.Sub(assigned.At) < readbackHoldsHandoff {
		return true
	}
	return false
}

// remindingIsMine is this position still working the aircraft: it has not
// handed it on, and it is not a position that has yet to identify it while
// another one has.
func remindingIsMine(state State, input contract.Input) bool {
	if state.handedOnBy(input.Station.ID) {
		return false
	}
	return state.IdentifiedBy == "" || state.IdentifiedBy == input.Station.ID
}
