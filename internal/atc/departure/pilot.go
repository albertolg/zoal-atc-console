package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot answers a pilot's transmission.
//
// The model reads the transmission; everything after that is deterministic. No
// value from the judgement is used without bounding it and resolving it against
// the published airspace or what Departure itself already said.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// A transmission naming another channel after a handoff is the pilot
	// reading back the new frequency on their way out. It gets no answer, which
	// would hold them on this one.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "departure_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_departure_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now, before
	// anything is judged. A readback still owed is still owed afterwards.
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
		// Handed on, and what came back is a goodbye, a garbled readback of the
		// new frequency, or nothing this position can place. Answering would
		// keep the aircraft here.
		return rec.Silent("departure_handed_on")
	}
	if state.HandedTo != "" && state.Handoff != "" && (interpreted == intentCheckIn ||
		interpreted == intentAltitudeRequest || interpreted == intentVectorRequest ||
		interpreted == intentResumeOwnNav || interpreted == intentRadioCheck) {
		// Handed on, and still asking this position for things. The level or
		// the turn is the next controller's to give, so the pilot is told again
		// where to go.
		if outcome, handled, err := m.handOnFromHere(ctx, rec, state, input); handled || err != nil {
			return outcome, err
		}
		return rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid),
			contract.ContactElements(state.HandedTo, state.HandoffHz, input.Station.FrequencyHz))
	}
	if state.Emergency != nil && (interpreted == intentOffProcedure || interpreted == intentUnknown) &&
		m.saidAirport(ctx, state, input, judged) != "" {
		// A field spelled out in an emergency, whatever else the call was read
		// as.
		return m.landing(ctx, rec, state, input, judged)
	}
	if heard.Doubted {
		// The model was not sure enough of its reading to act on. That is a
		// transmission in doubt, unlike one this position has no act for, so
		// the pilot is asked to repeat it and nothing is reasoned from it.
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
			// The pilot is reading back the direct this position just gave,
			// "direct FAWNS, resume own navigation", which the model may take
			// for a request.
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
		// Understood, and on no procedural list. "Say again" would tell the
		// pilot the words did not arrive, so they are told to stand by and
		// answered from what this position holds.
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

// identify answers a check-in with radar identification.
//
// FAA JO 7110.65 5-3-1 identifies a departure by watching its target leave the
// runway, which this console can do because it tracks the aircraft from the
// gate. Beyond identifiedNM from the field that no longer holds, and the
// aircraft is asked where it is unless its transponder code identifies it.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	reported, _ := requestedAltitude(judged.Slot("altitude_ft"))
	ownship := input.World.Ownship

	// The strip answers both questions below: which aircraft this target is,
	// and what level it is climbing to.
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
	// Described from the field outwards: the aircraft is northeast of the
	// airport.
	where.Bearing = contract.CompassPoint(fieldPosition.BearingTo(ownship.Position()))
	if where.DistanceNM > identifiedNM {
		// Too far out to be identified as a departure. A target displaying the
		// discrete code this facility assigned is still identified by it at any
		// distance (7110.65 5-3-1 b).
		return m.identified(ctx, rec, state, input, contact, byCode, where, fieldName(field))
	}

	contact.DistanceNM, contact.Bearing = where.DistanceNM, where.Bearing
	contact.ByCode = byCode
	rec.Add(eventRadarContact, contact)
	place := fieldName(field)
	if positionLeftOut(state, field, input.Station.Facility) {
		place = ""
	}
	return m.identifiedAndClimbing(ctx, rec, state, input, contact,
		radarContactWords(callsign, where, place, field.Standard()))
}

// identifiedAndClimbing says the aircraft is identified and, where the strip
// says what it is climbing to, confirms that level in the same transmission.
//
// The level is always the strip's. Where neither clearedAltitude nor
// climbNotPublished returns one, no level is given. Where the level belongs to somebody else's airspace, the
// aircraft is climbed as high as this position's own airspace goes.
func (m *Module) identifiedAndClimbing(ctx context.Context, rec *recorder, state State, input contract.Input, contact radarContact, identified contract.Words) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	cleared := contact.ClearedAltitudeFt
	if cleared <= 0 {
		cleared = m.climbNotPublished(ctx, state, input)
	}
	switch {
	case cleared <= 0, state.Climb != nil:
		// No level on the board, or this position has already assigned one and
		// does not reassign it on a second check-in.
		return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
	}
	if _, mine := m.beyondMyAirspace(ctx, input, cleared); mine && m.initialLevelHeld(ctx, input, cleared) {
		// The initial level Delivery cleared is above this airspace, with the
		// cruise still to come. The aircraft already holds it, and a lower one
		// would also cancel the SID's restrictions, so the clearance stands and
		// the aircraft is handed on before it leaves.
		return m.identifiedOnVectors(ctx, rec, state, input, contact, identified)
	}
	if _, mine := m.beyondMyAirspace(ctx, input, cleared); mine {
		// The strip's level, typically the filed cruise, is in somebody else's
		// airspace and this position cannot confirm it. The aircraft is climbed
		// as high as this airspace goes, and the next controller gives the
		// rest.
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
		// The turn must also clear the ground: with a higher level where it
		// needs one, or not given at all (terrain.go).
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
	// What has to come back is the instruction, not the identification. A
	// correction or reminder quotes this text, and must not repeat a "radar
	// contact" position the aircraft has since left.
	instruction := climbWords(callsign, cleared, field)
	if partWay {
		instruction = together(callsign, instruction, line("expect_higher"))
	}

	// Identification, climb and vector go out as one transmission, as one
	// exchange: "radar contact, climb and maintain one two thousand, fly
	// heading two five zero, vectors to TUKIR".
	own := instruction
	if vectored {
		instruction = together(callsign, instruction, turn.Words())
	}
	spoken := together(callsign, identified, instruction)

	// Both records carry the whole instruction and share the transmission's ID,
	// because one readback answers both and a reminder must quote all of it.
	climb := Climb{ID: issued, AltitudeFt: cleared, Phrase: contract.PhraseOf(instruction), Issued: input.Since()}
	if vectored {
		alone := contract.PhraseOf(own)
		climb.Own, climb.OwnSaid = alone.Text, alone.Said
	}
	rec.Add(eventClimbIssued, climbIssued{Climb: climb})
	if vectored {
		rec.Add(eventVectorIssued, vectorIssued{Vector: turn.within(issued, instruction)})
	}

	// An instruction rather than an advisory, because the level has to be read
	// back.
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
// turn a radar-vectored SID is owed. The turn is about the route, so a climb
// held back by traffic does not hold it back too.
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

// identified is the answer where the aircraft cannot be identified as a
// departure off the runway: by the code the clearance assigned it, or else by
// asking where it is.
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
