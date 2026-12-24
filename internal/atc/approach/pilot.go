package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Approach does when somebody talks to it.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "approach_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_approach_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Approach does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	if judged.Slot("runway") != "" && m.surfaces != nil && input.Station.Facility != "" {
		if surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility); err == nil && found {
			judged.Slots.CurrentRunway(surface, "runway")
		}
	}
	callsign := input.Flight.Callsign
	if heard.Doubted && !m.groundAnswersHere(ctx, input) {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has
		// no act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	if outcome, taken, err := m.calledFromTheGround(ctx, rec, state, input, heard); taken || err != nil {
		return outcome, err
	}

	if interpreted != intentDistress && interpreted != intentUrgency {
		if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, interpreted); taken || err != nil {
			return outcome, err
		}
	}

	if !state.Identified && (interpreted == intentDescentRequest || interpreted == intentReadback ||
		interpreted == intentApproachRequest) {
		// An approach request is the same first call. Into Seattle the
		// centre's handoff was followed by "which approach are we expecting?",
		// answered "say landing runway" by a position that had not yet said
		// radar contact and already knew the runway in use (A52). The
		// identification carries the approach to expect (4-7-10), which is
		// the answer to the question, and a runway the pilot named.
		// A first call from an aircraft this position has never identified is
		// a check-in, whatever the model made of the words around it — which is
		// the rule Departure learned on the same misreading. Into Vancouver,
		// "Vancouver Approach, AC21, descending niner thousand via one two
		// thousand" was read as a request for nine thousand and answered
		// "unable lower": the report of a descent another controller had
		// already cleared, refused by the one who had not yet said hello.
		return m.identify(ctx, rec, state, input, judged)
	}

	if state.HandedTo != "" && interpreted != intentDistress && interpreted != intentUrgency &&
		interpreted != intentMissedApproach && readsBackFrequency(input, state.HandedFrequencyHz) {
		// The frequency this position sent them to, said back: "one one
		// eight point three, good day". Into Miami that was answered "roger,
		// say intentions" (A53). Nothing is owed back.
		return rec.Silent("approach_frequency_change_read_back")
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(ctx, rec, state, input, judged)

	case intentFrequencyChange:
		return m.frequencyChange(ctx, rec, state, input)

	case intentMissedApproach:
		return m.missedApproach(ctx, rec, state, input, judged)

	case intentRadioCheck:
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentAcknowledgement:
		// "Standby, AC21" after being told to stand by. A controller does not
		// answer an acknowledgement; answering it with "say again" told a
		// pilot their reply had not arrived.
		return rec.Silent("approach_acknowledgement")

	case intentCheckIn:
		if state.MissedPending {
			// Back from the tower after going around: the call is the
			// missed approach, whatever else it says.
			return m.missedApproach(ctx, rec, state, input, judged)
		}
		return m.identify(ctx, rec, state, input, judged)

	case intentFieldInSight:
		return m.visual(ctx, rec, state, input, judged)

	case intentApproachRequest:
		return m.instrument(ctx, rec, state, input, judged)

	case intentDescentRequest:
		return m.descent(ctx, rec, state, input, judged)

	case intentTrafficInSight:
		return m.leaderInSight(ctx, rec, state, input)

	case intentReadback:
		if judged.Slot("established") == "yes" {
			// A report of being on the approach is not a readback of the
			// heading before it. Into Miami "established ILS runway 09" was
			// checked against "turn right heading two niner zero" and
			// answered "negative" (A53).
			return m.instrument(ctx, rec, state, input, judged)
		}
		if acknowledgesExpectation(state, judged) {
			// "Expect ILS runway zero six left approach" said back at CYUL was
			// answered "say again": the expectation is information, nothing
			// was outstanding to read back, and the readback path took that
			// for words it could not place. A pilot repeating the runway and
			// approach this position told them to expect, and nothing more,
			// has acknowledged it, and nothing is owed back (A11). Anything
			// else with nothing outstanding is still "say again": silence to
			// a clearance nobody issued would read as confirming it.
			return rec.Silent("approach_expectation_acknowledged")
		}
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentOffProcedure, intentUnknown:
		if state.Emergency != nil && state.HandedTo == "" {
			// Nobody in an emergency is stood by while this position reasons
			// about what they meant (A29), nor asked to say again a readback
			// they may not have been making.
			if intendsRunway(state) {
				// What they intend is already known: the runway they are
				// being worked onto. Into Miami "heading one five zero",
				// "unable" and the rest were each answered "roger, say
				// intentions" to a pilot who had asked to land on 09 (A53).
				// The answer is the next thing this position does for them
				// from where they are now.
				return m.instrument(ctx, rec, state, input, judged)
			}
			return rec.speak(input, contract.CategoryEmergencyAssistance,
				address(callsign, line("roger_intentions")))
		}
		if outstandingReadback(state) {
			// An instruction is waiting to be read back, and what came is
			// probably it, cut off or bent by the transcriber. Into Chicago
			// "descend and maintain four thousand" came back as "send and
			// maintain force out of the--" and was stood by (A27). The
			// readback check is the one that can tell, and its doubt is "say
			// again", never a stand-by.
			return m.readback(ctx, rec, state, stateVersion, input)
		}
		if state.MissedPending {
			return m.missedApproach(ctx, rec, state, input, judged)
		}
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

// identify is the check-in, and identification is the whole of it.
//
// An arrival is not identified by having departed anywhere, so what this
// controller can do instead is check the pilot's own report against the target
// it is looking at. FAA JO 7110.65 5-3-1 allows identification by correlating a
// position report with an observed target, and the correlation is the point: a
// pilot who says fifteen miles northeast while the console sees them ten miles
// south is not identification of anything, and saying "radar contact" to them
// would be identifying the wrong aircraft.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Identified {
		// Identified once is identified. A second call from an aircraft this
		// position already has is the pilot wanting something, and at CYUL
		// "requests runway 06L" was answered "radar contact" a second time.
		// A runway in the call is the runway they want to land on.
		if judged.Slot("runway") != "" {
			return m.instrument(ctx, rec, state, input, judged)
		}
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	contact := radarContact{}
	if altitude, ok := reportedAltitude(judged.Slot("altitude_ft")); ok {
		contact.AltitudeFt = altitude
	}

	field, issue := m.field(ctx, input)
	if issue != "" {
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	fieldPosition := field.Position()
	if !ownshipPosition.Usable() ||
		!fieldPosition.Usable() {
		rec.Add(eventIdentificationRefused, identificationRefused{Reason: "no_usable_position"})
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
	}

	observed := relative{
		DistanceNM: fieldPosition.DistanceNM(ownship.Position()),
		Bearing:    contract.CompassPoint(fieldPosition.BearingTo(ownship.Position())),
	}
	if reported, said := number(judged.Slot("distance_nm")); said {
		if difference := float64(reported) - observed.DistanceNM; difference > reportedToleranceNM ||
			difference < -reportedToleranceNM {
			rec.Add(eventIdentificationRefused, identificationRefused{
				Reason: "position_report_does_not_match", ReportedNM: float64(reported),
				ObservedNM: observed.DistanceNM,
			})
			return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
		}
	}
	if !sameDirection(judged.Slot("direction"), observed.Bearing) {
		rec.Add(eventIdentificationRefused, identificationRefused{
			Reason: "direction_does_not_match", ObservedNM: observed.DistanceNM,
		})
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign, m.standard(ctx, input)))
	}

	if !passing(state, field.ICAO) && !passing(state, input.Station.Facility) {
		if destination, source, elsewhere := m.landsElsewhere(ctx, input, field); elsewhere {
			rec.Add(eventPassingThrough, passingThrough{
				Facility: input.Station.Facility, Destination: destination, Reason: source,
			})
			state.Transit = input.Station.Facility
		}
	}
	if passing(state, input.Station.Facility) {
		// Not landing here: identified, and nothing about an approach. It is
		// worked until it is handed to whoever owns the sky it is flying into.
		contact.DistanceNM, contact.Bearing = observed.DistanceNM, observed.Bearing
		rec.Add(eventRadarContact, contact)
		return rec.instruct(input, contract.CategoryAdvisory,
			radarContactWords(callsign, observed, fieldName(field), field.Standard()), contract.Identified())
	}

	if runway := judged.Slot("runway"); runway != "" {
		contact.Runway = runway
	}
	// The approach to expect, said with the identification (FAA JO 7110.65
	// 4-7-10): the runway, and the approach this position will run them onto.
	// Into Toronto off IMEBA9, "landing north", the only thing said after radar
	// contact was "report Toronto Lester B Pearson Intl in sight" at forty-six
	// miles and fifteen thousand feet. The pilot had no runway and no approach to
	// brief, and the visual was all this position offered.
	expected, expectedRunway, expecting := contract.Procedure{}, "", false
	if state.Approach == nil && !state.FieldInSight {
		wanted := contact.Runway
		if wanted == "" {
			wanted = state.Runway
		}
		// Only with the kind said too: "with information Zulu" is the ATIS.
		if letter := letterSaid(judged.Slot("letter")); letter != "" && judged.Slot("approach") != "" {
			runway := wanted
			if runway == "" {
				runway, _ = m.runwayInUse(ctx, input)
			}
			kind := contract.ApproachKind(strings.ToLower(strings.TrimSpace(judged.Slot("approach"))))
			if chosen, found, named := pickNamed(field.Approaches(runway), kind, letter, ""); found && named {
				asked := Requested{Runway: runway, Ident: chosen.Ident}
				rec.Add(eventApproachRequested, asked)
				state.Requested = &asked
			}
		}
		expected, expectedRunway, expecting = m.expectedFor(ctx, state, input, wanted)
		if expecting && contact.Runway == "" {
			contact.Runway = expectedRunway
			// Nobody asked for it: it is the field's, and follows the field.
			if wanted == "" || sameRunway(wanted, state.FieldRunway) {
				contact.FieldRunway = expectedRunway
			}
		}
	}
	contact.DistanceNM, contact.Bearing = observed.DistanceNM, observed.Bearing
	rec.Add(eventRadarContact, contact)

	// The altimeter (A62): with the identification under the FAA and in
	// Canada, with the descent to an altitude under ICAO and in the UK.
	var onContact, qnh contract.Words
	setting := ""
	if altimeter, reading, known := m.altimeterReading(ctx, input); known && !state.AltimeterGiven {
		setting = reading
		if field.Standard().ICAOFamily() {
			qnh = altimeter
		} else {
			onContact = altimeter
			rec.Add(eventAltimeterGiven, altimeterGiven{Setting: setting})
		}
	}
	contactWords := radarContactWithAltimeter(callsign, observed, fieldName(field), field.Standard(), onContact)

	if expecting {
		// Brought down from the altitude the centre handed it over at, with
		// the identification, rather than at twenty-five miles (A43).
		spoken := contactWords
		planning := state
		planning.Runway = expectedRunway
		descent, descending := m.identifyingDescent(ctx, rec, planning, input, qnh, setting)
		if descending {
			spoken = withDescent(spoken, callsign, descent)
		}
		category := contract.CategoryAdvisory
		if state.Requested == nil && m.visualExpected(ctx, input, field) {
			// The field is in visual conditions, and a US approach control
			// runs arrivals onto the visual: the pilot briefs it and reports
			// the field. Vectors still go to the instrument final, which is
			// the approach a pilot who never sees the field is cleared for
			// instead.
			category = contract.CategoryInstruction
			spoken = joined(" ", spoken, expectVisualWords("", expectedRunway), reportFieldWords("", fieldName(field)))
		} else {
			spoken = joined(" ", spoken, expectApproachWords("", expected, expectedRunway))
		}
		if !descending {
			return rec.instruct(input, category, spoken, contract.Identified())
		}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: descent})
		return rec.instruct(input, contract.CategoryInstruction, spoken, contract.Identified(m.assignmentElements(ctx, input, descent, state.Assigned)...),
			readbacks.Arm(descent.ID, input.Since()))
	}
	// Nothing published for the runway, or no runway known: the visual is the
	// approach there is, and 7-4-3 will not let it be issued until the airport
	// is in sight.
	if state.Approach == nil && !state.FieldInSight {
		return rec.instruct(input, contract.CategoryInstruction,
			joined(" ", contactWords, reportFieldWords("", fieldName(field))), contract.Identified())
	}
	return rec.instruct(input, contract.CategoryAdvisory, contactWords, contract.Identified())
}

func fieldName(field contract.Airport) string {
	if field.Name != "" {
		return field.Name
	}
	return field.ICAO
}
