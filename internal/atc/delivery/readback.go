package delivery

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the shared rule, by transmission category rather than by
// role.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback is where Delivery finds out whether the pilot has what it gave them.
//
// The shared readback package compares the clearance that went out with the
// transmission that came back. Delivery decides what follows: a wrong element
// is corrected by saying that element right, and a missing one is asked for.
// Neither repeats the whole clearance.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing outstanding to read back.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	clearance := *state.Clearance
	instruction := m.owedReadback(ctx, rec, state, input)

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleDelivery,
		Instruction:  instruction,
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	return m.answerReadback(ctx, rec, input, clearance, instruction, verdict)
}

// owedReadback is what the pilot owes back of the clearance outstanding: the
// whole of it, or the one element since corrected or asked for. The menu's
// readback button reads back exactly this.
func (m *Module) owedReadback(ctx context.Context, rec *recorder, state State, input contract.Input) readback.Instruction {
	clearance := *state.Clearance
	callsign := input.Flight.Callsign
	profile := m.profile(ctx, rec, state, input)

	// After a correction only the corrected element is owed. Checking the reply
	// against the whole clearance would report the other elements missing.
	instruction := readback.Instruction{Text: clearance.Text, Must: mustComeBack(clearance, profile),
		Spoken: heardIn(input, clearance.words())}
	if corrected := element(clearance.Corrected); corrected != "" {
		if said := correctionFor(clearance, corrected); said != nil {
			instruction = readback.Instruction{
				Text: correctionWords(callsign, said).In(contract.LanguageEnglish), Must: []string{string(corrected)},
				Spoken: heardIn(input, correctionWords(callsign, said)),
			}
		}
	} else if asked := element(clearance.AskedFor); asked != "" {
		// The same for an element that was asked for rather than corrected.
		if said := correctionFor(clearance, asked); said != nil {
			instruction = readback.Instruction{
				Text: address(callsign, then(said, ".")).In(contract.LanguageEnglish), Must: []string{string(asked)},
				Spoken: heardIn(input, address(callsign, then(said, "."))),
			}
		}
	}
	return instruction
}

func (m *Module) answerReadback(ctx context.Context, rec *recorder, input contract.Input, clearance Clearance, instruction readback.Instruction, verdict readback.Verdict) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if verdict.Result == readback.Incorrect {
		wrong, known := elementNamed(verdict.Element)
		if known && verdict.Missing && !slices.Contains(instruction.Must, string(wrong)) {
			// The element is missing but this facility does not need it back. A
			// wrong element is reported before a missing one, so nothing was said
			// wrongly and the readback is complete.
			return m.readBackCorrectly(ctx, rec, input, clearance)
		}
		switch {
		case !known:
			// Something is wrong and Delivery cannot tell which element, so it
			// neither corrects nor accepts the readback.
			return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
		case verdict.Missing:
			return m.askBack(rec, input, clearance, wrong)
		default:
			return m.correct(rec, input, clearance, wrong, verdict.Heard)
		}
	}
	if verdict.Result != readback.Correct {
		// The check gave no reliable verdict, so the clearance is not confirmed.
		// The readback timer is still running, which bounds this.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	return m.readBackCorrectly(ctx, rec, input, clearance)
}

// readBackCorrectly confirms a clearance's readback and sends the pilot to
// Ground.
func (m *Module) readBackCorrectly(ctx context.Context, rec *recorder, input contract.Input, clearance Clearance) (contract.Outcome, error) {
	rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: clearance.ID, ReadBack: true, At: input.Since()})
	return m.handToGround(ctx, rec, input, clearance, true)
}

// handoffOwed is a clearance read back whose "contact Ground" did not play in
// the cockpit, so the reducer kept the aircraft here.
func (s *State) handoffOwed() bool {
	return s.Clearance != nil && s.Clearance.ReadBack && !s.HandedToGround
}

// handToGround sends the pilot to Ground, or confirms the readback where the
// field publishes no Ground. coordinate tells Ground the aircraft is coming,
// and is false when only repeating the words.
func (m *Module) handToGround(ctx context.Context, rec *recorder, input contract.Input, clearance Clearance, coordinate bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleGround)
	if published == 0 {
		// The field publishes no Ground position, so there is nobody to send the
		// pilot to.
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign),
			cancelReadbackTimer(clearance.ID))
	}
	rec.Add(eventHandedToGround, handedToGround{FrequencyHz: channel})
	// If the pilot never hears the frequency they are still on this one, so the
	// handoff has to be undone.
	rec.awaiting(input, pendingHandoff, nil)
	if coordinate {
		rec.coordinate(coordinationHandoff, contract.RoleGround, handoff{
			Callsign: callsign, DestinationICAO: clearance.DestinationICAO, SquawkCode: clearance.Squawk,
		})
	}
	ground := m.groundCalled(ctx, input)
	return rec.instruct(input, contract.CategoryInstruction, handoffWords(callsign, ground, channel, input.Station.FrequencyHz, m.standard(ctx, input)),
		contract.ContactElements(ground, channel, input.Station.FrequencyHz), cancelReadbackTimer(clearance.ID))
}

// mustComeBack is the elements without which a readback is incomplete.
//
// The code always is: radar identifies the aircraft by it, and it can be
// checked against the transponder.
//
// The level depends on the order the field works to. The FAA order needs it
// back; the Canadian one only when it was amended (TC AIM 2026-1 RAC 6.1).
// Under climb-via and a published climb no altitude was assigned.
//
// The limit and the procedure are checked when said, but leaving them out does
// not make the readback incomplete (7110.65BB 2-4-3).
func mustComeBack(clearance Clearance, profile Profile) []string {
	must := []string{string(elementSquawk)}
	if clearance.assigned() > 0 && !clearance.PublishedClimb && !clearance.ClimbVia &&
		(profile.AltitudeMustBeReadBack || clearance.Amended) {
		must = append(must, string(elementAltitude))
	}
	return must
}

// elementNamed is the model's word for what went wrong, resolved to one of
// Delivery's own elements. An unrecognised name is reported as unknown rather
// than guessed at.
func elementNamed(name string) (element, bool) {
	switch strings.ToLower(strings.TrimSpace(strings.ReplaceAll(name, " ", "_"))) {
	case "squawk", "squawk_code", "transponder", "transponder_code", "beacon", "beacon_code", "code":
		return elementSquawk, true
	case "altitude", "altitude_ft", "level", "flight_level", "climb", "initial_altitude":
		return elementAltitude, true
	case "destination", "destination_icao", "clearance_limit", "limit":
		return elementDestination, true
	default:
		return "", false
	}
}

// correctionFor is one element of the standing clearance, said correctly, or
// nil for an element Delivery has no words for.
func correctionFor(clearance Clearance, wrong element) contract.Words {
	switch wrong {
	case elementSquawk:
		return squawkWords(clearance.Squawk)
	case elementAltitude:
		if level := clearance.assigned(); level > 0 {
			return climbWords(level, clearance.assignedIsFlightLevel(), clearance.Standard)
		}
		return line("climb_maintain_bare")
	case elementDestination:
		return clearedLimitWords(clearance)
	default:
		return nil
	}
}

// correct says the one element the pilot got wrong. The clearance is unchanged
// but goes out under a new transmission ID, so the correction's delivery and
// readback are tracked separately.
func (*Module) correct(rec *recorder, input contract.Input, clearance Clearance, wrong element, heard string) (contract.Outcome, error) {
	said := correctionFor(clearance, wrong)
	if said == nil {
		// No words for this element, so ask again rather than send an empty
		// correction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	rec.Add(eventReadbackRejected, readbackRejected{
		ID: clearance.ID, Element: string(wrong),
		Expected: expectedValue(clearance, wrong), Heard: heard,
	})
	reissued := clearance
	reissued.ID = input.TransmissionID()
	reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
	reissued.ReminderOwedSince = time.Time{}
	reissued.Corrected = string(wrong)
	reissued.AskedFor = ""
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: reissued})
	// The aircraft already holds this clearance, so if the correction never
	// arrives the earlier one is restored rather than withdrawn.
	rec.awaiting(input, pendingReplacement, &clearance)
	return rec.speak(input, categoryFor(clearance.Rules),
		correctionWords(input.Flight.Callsign, said))
}

// expectedValue is what Delivery issued for this element, taken from the
// clearance rather than from the model's verdict.
func expectedValue(clearance Clearance, wrong element) string {
	switch wrong {
	case elementSquawk:
		return clearance.Squawk
	case elementAltitude:
		return strconv.Itoa(clearance.assigned())
	case elementDestination:
		return clearance.DestinationICAO
	default:
		return ""
	}
}

// askBack asks for an element that had to come back and did not. The clearance
// stands and nothing is reissued.
//
// The model may never find the element, so the prompts are bounded. Past the
// bound the readback is recorded incomplete rather than accepted (2-4-3), and
// later positions must not treat it as acknowledged.
func (*Module) askBack(rec *recorder, input contract.Input, clearance Clearance, want element) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if clearance.Asked >= maxReadbackAsks {
		rec.Add(eventReadbackIncomplete, readbackIncomplete{
			ID: clearance.ID, Element: string(want), Abandoned: true,
		})
		// "Roger" only says the transmission was received. "Readback correct"
		// would be false.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign),
			cancelReadbackTimer(clearance.ID))
	}
	rec.Add(eventReadbackIncomplete, readbackIncomplete{
		ID: clearance.ID, Element: string(want),
	})
	rec.awaiting(input, pendingReadbackPrompt, nil)
	return rec.speak(input, contract.CategoryAdvisory, readBackWords(callsign, want))
}

// squawkReport is the pilot saying what they are squawking. It is a fact about
// the aircraft rather than a readback, so it is only compared with the assigned
// code.
func (m *Module) squawkReport(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	heard := spokenCode(judged.Slot("squawk"))
	if state.Clearance == nil || heard == "" {
		// Delivery assigned no code to compare with, or no code was heard.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	clearance := *state.Clearance
	if heard != clearance.Squawk {
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: clearance.ID, Element: "squawk", Expected: clearance.Squawk, Heard: heard,
		})
		return rec.instruct(input, contract.CategoryInstruction,
			squawkCorrectionWords(callsign, clearance.Squawk), []contract.Element{contract.Squawk(clearance.Squawk)})
	}
	rec.Add(eventSquawkConfirmed, squawkConfirmed{Squawk: heard, Source: "pilot"})
	if (clearance.Corrected == string(elementSquawk) || clearance.AskedFor == string(elementSquawk)) && !clearance.ReadBack {
		// The code was the only element still owed after a correction or a
		// prompt, so reporting it completes the readback.
		return m.readBackCorrectly(ctx, rec, input, clearance)
	}
	return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
}

// spokenCode reduces a transcribed transponder code to its four digits, or
// nothing for any other number of digits, so a partial code is never compared.
func spokenCode(spoken string) string {
	var digits strings.Builder
	for _, char := range spoken {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}
	if digits.Len() != 4 {
		return ""
	}
	return digits.String()
}
