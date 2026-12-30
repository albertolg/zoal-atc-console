package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot answers a pilot's transmission.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// A transmission naming another channel after the aircraft has been sent
	// on is the readback of the frequency change, not a call to answer.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "approach_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_approach_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// without judging anything. A readback still owed is still owed
	// afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called handles a transmission that has to be understood: it is judged,
// recorded and answered by its intent.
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
		// That is a transmission in doubt, unlike a confident reading this
		// position has no act for, so it is asked for again.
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
		// Until this position has identified the aircraft, any of these is a
		// check-in, whatever the model made of the words. A reported descent
		// may be one another controller cleared, and the identification
		// already carries the approach to expect (4-7-10) and any runway the
		// pilot named.
		return m.identify(ctx, rec, state, input, judged)
	}

	if state.HandedTo != "" && interpreted != intentDistress && interpreted != intentUrgency &&
		interpreted != intentMissedApproach && readsBackFrequency(input, state.HandedFrequencyHz) {
		// The frequency this position sent them to, said back. Nothing is owed
		// in reply.
		return rec.Silent("approach_frequency_change_read_back")
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(ctx, rec, state, input, judged)

	case intentFrequencyChange:
		return m.frequencyChange(ctx, rec, state, input)

	case intentMissedApproach:
		return m.missedApproach(ctx, rec, state, input, judged)

	case intentUnableApproach:
		return m.unableApproach(ctx, rec, state, input)

	case intentRadioCheck:
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentAcknowledgement:
		// A controller does not answer an acknowledgement, and "say again"
		// would tell the pilot their reply had not arrived.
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
			// Being established on the approach is a report, not a readback of
			// the heading before it.
			return m.instrument(ctx, rec, state, input, judged)
		}
		if acknowledgesExpectation(state, judged) {
			// A pilot repeating the runway and approach they were told to
			// expect, and nothing more, has acknowledged information that
			// needs no readback. Anything else with nothing outstanding is
			// still "say again": silence would read as confirming a clearance
			// nobody issued.
			return rec.Silent("approach_expectation_acknowledged")
		}
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentOffProcedure, intentUnknown:
		if state.Emergency != nil && state.HandedTo == "" {
			// A pilot in an emergency is never told to stand by, nor asked to
			// say again a readback they may not have been making.
			if intendsRunway(state) {
				// Their intention is already known: the runway they are being
				// worked onto. Answer with the next step toward it from where
				// they are now.
				return m.instrument(ctx, rec, state, input, judged)
			}
			return rec.speak(input, contract.CategoryEmergencyAssistance,
				address(callsign, line("roger_intentions")))
		}
		if outstandingReadback(state) {
			// An instruction is waiting to be read back, and this is probably
			// it, cut off or garbled by the transcriber. The readback check
			// can tell, and its doubt is "say again" rather than a stand-by.
			return m.readback(ctx, rec, state, stateVersion, input)
		}
		if state.MissedPending {
			return m.missedApproach(ctx, rec, state, input, judged)
		}
		// Heard clearly, but no procedure covers it. "Say again" would wrongly
		// tell the pilot the words did not arrive, so they are told to stand
		// by and answered from what this position holds.
		return m.unplaced(ctx, rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear judges a transmission and records the judgement, including a failed
// one.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission is the one to answer now, so an older question
	// still being worked on is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	rec.Add(eventPilotTurnObserved, heard.Observed(intentUnknown, judgeErr))
	return heard, judgeErr
}

// identify handles a check-in. FAA JO 7110.65 5-3-1 allows identification by
// correlating a position report with an observed target, so any distance and
// direction the pilot reports must match what the console sees. "Radar
// contact" on a mismatch would identify the wrong aircraft.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Identified {
		// Already identified, so the pilot wants something else. A runway in
		// the call is the runway they want to land on.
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

	place := fieldName(field)
	if m.positionLeftOut(ctx, state, input, judged, field.Standard()) {
		place = ""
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
		// Not landing here: identified, with nothing about an approach. It is
		// worked until it is handed to whoever owns the airspace it is flying
		// into.
		contact.DistanceNM, contact.Bearing = observed.DistanceNM, observed.Bearing
		rec.Add(eventRadarContact, contact)
		return rec.instruct(input, contract.CategoryAdvisory,
			radarContactWords(callsign, observed, place, field.Standard()), contract.Identified())
	}

	if runway := judged.Slot("runway"); runway != "" {
		contact.Runway = runway
	}
	// The approach to expect goes with the identification (FAA JO 7110.65
	// 4-7-10), so the pilot can brief the runway and the approach they will be
	// vectored to.
	expected, expectedRunway, expecting := contract.Procedure{}, "", false
	if state.Approach == nil && !state.FieldInSight {
		wanted := contact.Runway
		if wanted == "" {
			wanted = state.Runway
		}
		// A letter counts only with an approach kind: "with information Zulu"
		// is the ATIS.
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
			// Nobody asked for it, so it follows the field's runway in use.
			if wanted == "" || sameRunway(wanted, state.FieldRunway) {
				contact.FieldRunway = expectedRunway
			}
		}
	}
	contact.DistanceNM, contact.Bearing = observed.DistanceNM, observed.Bearing
	rec.Add(eventRadarContact, contact)

	// The altimeter goes with the identification under the FAA and in Canada,
	// and with the descent to an altitude under ICAO and in the UK.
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
	contactWords := radarContactWithAltimeter(callsign, observed, place, field.Standard(), onContact)

	if expecting {
		// The first descent goes with the identification, so the aircraft does
		// not stay at its handover altitude until it is close in.
		spoken := contactWords
		planning := state
		planning.Runway = expectedRunway
		descent, descending := m.identifyingDescent(ctx, rec, planning, input, qnh, setting)
		if descending {
			spoken = withDescent(spoken, callsign, descent)
		}
		category := contract.CategoryAdvisory
		if state.Requested == nil && m.brief(ctx, rec, state, input, field, expectedRunway) {
			// The field is in visual conditions, and a US approach control
			// runs arrivals onto the visual: the pilot briefs it and reports
			// the field. Vectors still go to the instrument final, the
			// approach for a pilot who never sees the field.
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
