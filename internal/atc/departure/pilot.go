package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Departure does when somebody talks to it.
//
// The model reads the transmission; everything after that is deterministic.
// Nothing below takes a value from the judgement without bounding it and
// resolving it against the published airspace or against what Departure itself
// already said.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "departure_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_departure_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Departure does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	callsign := input.Flight.Callsign
	if state.Emergency == nil && state.HandedTo != "" && (heard.Doubted || interpreted == intentReadback ||
		interpreted == intentOffProcedure || interpreted == intentUnknown) {
		// Handed on, and what came back is a goodbye, a readback of the new
		// frequency the matcher could not read ("1 2 4.0 2, 8 8 2 1"; "1 to
		// 1.9 good day"), or nothing this position can place. Answering it
		// kept the aircraft here: the CYYZ departure was told "negative" and
		// its whole check-in again, and the CYUL arrival "stand by".
		return rec.Silent("departure_handed_on")
	}
	if state.HandedTo != "" && state.Handoff != "" && (interpreted == intentCheckIn ||
		interpreted == intentAltitudeRequest || interpreted == intentVectorRequest ||
		interpreted == intentResumeOwnNav || interpreted == intentRadioCheck) {
		// Handed on, and still asking this position for things. The level
		// or the turn is the next controller's to give now: out of Toronto,
		// "request flight level 330" eighteen seconds after "contact Toronto
		// Center" was answered "unable higher", which kept the pilot here
		// arguing about a climb. What they need is where to go, again.
		if outcome, handled, err := m.handOnFromHere(ctx, rec, state, input); handled || err != nil {
			return outcome, err
		}
		return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid),
			contract.ContactElements(state.HandedTo, state.HandoffHz, input.Station.FrequencyHz))
	}
	if state.Emergency != nil && (interpreted == intentOffProcedure || interpreted == intentUnknown) &&
		m.saidAirport(ctx, state, input, judged) != "" {
		// A field spelled out in an emergency, whatever else the call was read
		// as (Center C101).
		return m.landing(ctx, rec, state, input, judged)
	}
	if heard.Doubted {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has
		// no act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, judged); taken || err != nil {
		return outcome, err
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(ctx, rec, state, input, judged)

	case intentLandingRequest:
		if state.Emergency != nil {
			return m.landing(ctx, rec, state, input, judged)
		}
		return m.unplaced(ctx, rec, state, input)

	case intentRadioCheck:
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentCheckIn:
		return m.identify(ctx, rec, state, input, judged)

	case intentVectorRequest:
		return m.vector(ctx, rec, state, input)

	case intentResumeOwnNav:
		if said, waiting := outstanding(state); waiting && said.vector &&
			state.Vector != nil && state.Vector.Direct {
			// "Direct FAWNS, resume own navigation" is what this position
			// just told them, and saying it back is a readback whatever the
			// model calls it. Out of CYUL it was answered with "resume own
			// navigation" again, and the readback of that with "roger".
			return m.readback(ctx, rec, state, stateVersion, input, judged)
		}
		return m.resumeNavigation(rec, state, input)

	case intentAltitudeRequest:
		return m.climb(ctx, rec, state, input, judged)

	case intentTrafficInSight:
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))

	case intentReadback:
		return m.readback(ctx, rec, state, stateVersion, input, judged)

	case intentOffProcedure, intentUnknown:
		// Heard perfectly, and on no procedural list. "Say again" is false
		// here rather than merely unhelpful — it tells the pilot the words did
		// not arrive — so they are stood by and answered from what this
		// position holds.
		return m.unplaced(ctx, rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission that has reached this position is the thing to
	// answer now, and the older question is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	rec.Add(eventPilotTurnObserved, heard.Observed(intentUnknown, judgeErr))
	return heard, judgeErr
}

// identify is the check-in, and radar identification is the whole of it.
//
// FAA JO 7110.65 5-3-1 identifies a departure by watching its target leave the
// runway, which is the one method this console can actually satisfy: it has
// been tracking this aircraft since the gate, and Tower handed it over off a
// runway at this field. Beyond a sensible distance from the field that story is
// no longer what is happening, and the aircraft is asked where it is rather
// than told it has been identified.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	reported, _ := requestedAltitude(judged.Slot("altitude_ft"))
	ownship := input.World.Ownship

	// What the aircraft is cleared to do, as the position that cleared it wrote
	// it down. Read before anything is decided, because it answers both of the
	// questions below: which aircraft this target is, and what level it is
	// climbing to.
	strip, onTheBoard := m.cleared(ctx, input)
	byCode := onTheBoard && squawkingAssignedCode(strip, ownship)
	contact := radarContact{AltitudeFt: reported, ClearedAltitudeFt: clearedAltitude(strip, onTheBoard)}

	field, issue := m.field(ctx, input)
	if issue != "" {
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
		return m.identified(ctx, rec, state, input, contact, byCode, relative{}, "")
	}
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		return m.identified(ctx, rec, state, input, contact, byCode, relative{}, "")
	}
	where := see(ownship, field.LatitudeDeg, field.LongitudeDeg)
	// Described from the field outwards, which is how a position is given: the
	// aircraft is northeast of the airport, not the airport southwest of it.
	where.Bearing = contract.CompassPoint(fieldPosition.BearingTo(ownship.Position()))
	if where.DistanceNM > identifiedNM {
		// The departure story has run out. The code has not: a target
		// displaying the discrete code this facility assigned is identified by
		// it however far out it is (7110.65 5-3-1 b), and it is given the
		// position anyway because a pilot who hears "radar contact" wants to
		// know where the controller thinks they are.
		return m.identified(ctx, rec, state, input, contact, byCode, where, fieldName(field))
	}

	contact.DistanceNM, contact.Bearing = where.DistanceNM, where.Bearing
	contact.ByCode = byCode
	rec.Add(eventRadarContact, contact)
	return m.identifiedAndClimbing(ctx, rec, state, input, contact,
		radarContactWords(callsign, where, fieldName(field), field.Standard()))
}

// identifiedAndClimbing says the aircraft is identified and, where the board
// says what it is climbing to, gives it that level in the same breath.
//
// A departure checking in has a level already: the position that cleared it
// wrote one on the strip, and until a radar controller says it out loud the
// aircraft is climbing to an altitude nobody on frequency has confirmed. Real
// check-ins are answered "radar contact, climb and maintain five thousand" for
// exactly that reason, and this console said only the first half — the pilot
// was identified and then left alone.
//
// It is the strip's level and never an invention. Where the clearance was a
// climb-via or a published climb the strip carries a cruise level rather than
// an assignment, clearedAltitude returns nothing, and this says nothing:
// "climb via the SID" needs the procedure decoded and this controller does not
// have it. Where the level belongs to somebody else's airspace it is not given
// either, by the same rule that refuses one the pilot asks for.
func (m *Module) identifiedAndClimbing(ctx context.Context, rec *recorder, state State, input contract.Input, contact radarContact, identified contract.Words) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	cleared := contact.ClearedAltitudeFt
	switch {
	case cleared <= 0, state.Climb != nil:
		// No level on the board, or this position has already assigned one and
		// is not going to reassign it on a second check-in.
		return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
	}
	if _, mine := m.beyondMyAirspace(ctx, input, cleared); mine && m.initialLevelHeld(ctx, input, cleared) {
		// Above this airspace, and the level Delivery chose to clear the
		// aircraft to first, with its cruise still to come. Out of Hanoi AC21
		// was cleared "climb via SID to flight level one six zero", the top of
		// the NAH3A, and checked in with Departure, whose published sky stops
		// at 15,500 feet: it was told "climb and maintain flight level one five
		// zero" — a level lower than the one it held, which also cancelled the
		// SID's restrictions (P47). A level the aircraft already holds is not
		// this position's to take away for want of airspace; the clearance
		// stands, and the aircraft is handed on before it leaves.
		return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
	}
	if _, mine := m.beyondMyAirspace(ctx, input, cleared); mine {
		// Somebody else's sky. The strip's level is the cruise the flight plan
		// filed — FL340 out of Ottawa, where the terminal area tops out at
		// twelve and a half thousand — and this position cannot confirm a level
		// it does not own.
		//
		// What it can do is the thing a terminal controller actually does with
		// a departure going to the flight levels: climb it as high as this
		// airspace goes and let the next controller give the rest. Saying
		// nothing was the whole of the answer here, and it left a radar-
		// identified aircraft with no level from the only controller talking to
		// it, climbing on a clearance the last position read out on the ground.
		ceiling := m.assignableCeiling(ctx, input, cleared)
		if ceiling <= 0 {
			// No level between the aircraft and the top of this airspace, or no
			// published boundary to find one in. The aircraft keeps the
			// clearance it has.
			return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
		}
		cleared = ceiling
	}

	// Separated from every other aircraft, or as far toward it as is (FAA JO
	// 7110.65 5-5-4, 4-5-1). The rest is owed and given when the traffic is
	// clear.
	partWay := false
	turn, vectored := m.onVectors(ctx, state, input)
	if vectored {
		// And clear of the ground: with a higher level where the turn needs
		// one, or without the turn (terrain.go).
		climbTo, safe := m.overGround(ctx, state, input, turn, cleared)
		if !safe {
			holdVector(rec, &state, turn)
			vectored = false
		} else if climbTo > 0 {
			cleared = climbTo
		}
	}
	along, lowest := input, 0
	if vectored {
		// Checked along the heading it is about to be given, not the one it
		// has.
		along, lowest = m.alongTurn(ctx, input, turn), m.lowestAlong(ctx, input, turn)
	} else if lowest = m.lowestLevel(ctx, state, input); m.aboveSea(ctx, input, cleared) < lowest {
		// A descent under the ground ahead is not confirmed.
		return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
	}
	if level, exact := m.clearLevel(ctx, along, cleared, lowest); !exact {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: cleared})
		if level == 0 {
			state.WantedFt = cleared
			return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
		}
		cleared, partWay = level, true
	}

	field, _ := m.field(ctx, input)
	issued := input.TransmissionID()
	// What has to come back is the instruction, not the identification: a
	// pilot does not read back "radar contact", and a correction or reminder
	// that quotes it says it again. Out of CYUL, "negative" and two "verify
	// readback"s each opened with "radar contact, one mile south of Montreal
	// Trudeau" a minute after the aircraft had left that mile behind.
	instruction := climbWords(callsign, cleared, field)
	if partWay {
		instruction = together(callsign, instruction, line("expect_higher"))
	}

	// One transmission, because it is one exchange. "Radar contact, climb and
	// maintain one two thousand, fly heading two five zero, vectors to TUKIR"
	// is what a departure checking in off a vector SID is actually answered
	// with, and splitting it would key the microphone twice at a crew who are
	// hand-flying a climb.
	own := instruction
	if vectored {
		instruction = together(callsign, instruction, turn.Words())
	}
	spoken := together(callsign, identified, instruction)

	// Both records carry the whole transmission and share its ID, because one
	// transmission is what went out and one readback answers it. A reminder
	// that quoted only half of it would be asking the pilot to confirm
	// something this position never said on its own.
	climb := Climb{ID: issued, AltitudeFt: cleared, Phrase: contract.PhraseOf(instruction), Issued: input.Since()}
	if vectored {
		alone := contract.PhraseOf(own)
		climb.Own, climb.OwnSaid = alone.Text, alone.Said
	}
	rec.Add(eventClimbIssued, climbIssued{Climb: climb})
	if vectored {
		rec.Add(eventVectorIssued, vectorIssued{Vector: turn.within(issued, instruction)})
	}

	// An instruction rather than an advisory now, because half of it is one and
	// the level has to come back.
	elements := []contract.Element{m.levelElement(ctx, input, cleared)}
	if vectored {
		elements = append(elements, turn.elements()...)
	}
	return rec.instruct(input, contract.CategoryInstruction, spoken, contract.Identified(elements...),
		readbacks.Arm(issued, input.Since()))
}

// climbingTo is the level an aircraft checking in is going to, as
// assignedAltitude will answer it once the contact is on the record.
func (c *radarContact) climbingTo(state State) int {
	if c.ClearedAltitudeFt > 0 {
		state.ClearedAltitudeFt = c.ClearedAltitudeFt
	}
	if c.AltitudeFt > 0 {
		state.ReportedAltitudeFt = c.AltitudeFt
	}
	return assignedAltitude(state)
}

// identifiedOnVectors is radar contact without a climb, which still carries the
// turn a radar-vectored SID is owed.
//
// The vector used to ride only on the check-in's climb. At CYOW AC21 checked in
// off CYOW4 with a B738 at 3,600 feet holding its level, so the climb was owed
// rather than given and the answer was "radar contact" alone; the climb went out
// a second later on its own and the turn never did, until the pilot asked for
// vectors two minutes later. The turn is about the route, not the traffic.
func (m *Module) identifiedOnVectors(ctx context.Context, rec *recorder, state State, input contract.Input, contact radarContact, identified contract.Words) (contract.Outcome, error) {
	turn, vectored := m.onVectors(ctx, state, input)
	if !vectored || !m.turnHolds(ctx, state, input, turn) {
		// No turn owed, or none that keeps the traffic clear: the turn waits
		// and comes with the climb (owedLevel) or when asked.
		return rec.instruct(input, contract.CategoryAdvisory, identified, contract.Identified())
	}
	climbTo, safe := m.overGround(ctx, state, input, turn, contact.climbingTo(state))
	if !safe {
		holdVector(rec, &state, turn)
		return rec.instruct(input, contract.CategoryAdvisory, identified, contract.Identified())
	}
	if climbTo > 0 {
		return m.issueClimbingTurn(ctx, rec, input, turn, climbTo, identified)
	}
	spoken := together(input.Flight.Callsign, identified, turn.Words())
	turn.ID = input.TransmissionID()
	rec.Add(eventVectorIssued, vectorIssued{Vector: turn})
	return rec.instruct(input, contract.CategoryInstruction, spoken, contract.Identified(turn.elements()...),
		readbacks.Arm(turn.ID, input.Since()))
}

// identified is the answer where the departure story does not hold on its own:
// either this target is displaying the code the clearance assigned it, or this
// controller has to ask where the aircraft is.
func (m *Module) identified(ctx context.Context, rec *recorder, state State, input contract.Input, contact radarContact, byCode bool, where relative, field string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if !byCode {
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
	}
	contact.ByCode = true
	if field != "" {
		contact.DistanceNM, contact.Bearing = where.DistanceNM, where.Bearing
	}
	rec.Add(eventRadarContact, contact)
	return m.identifiedAndClimbing(ctx, rec, state, input, contact,
		radarContactWords(callsign, where, field, m.standard(ctx, input)))
}

// fieldName is what the field is called on the radio, which is its published
// name when it has one and its identifier when it does not.
func fieldName(field contract.Airport) string {
	if field.Name != "" {
		return field.Name
	}
	return field.ICAO
}
