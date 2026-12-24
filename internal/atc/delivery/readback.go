package delivery

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Delivery applies to every transmission
// this package builds, and it is the shared one: what has to come back is
// decided by what kind of thing was said, not by the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback is where Delivery finds out whether the pilot has what it gave them.
//
// The comparison is the shared readback package's: the clearance that went out
// against the transmission that came back. What Delivery owns is everything
// after the verdict, and that is where its readback differs from every other
// role's. Said wrongly outranks not said at all, because one of them is a pilot
// who has written down something this controller did not issue and the other is
// a pilot who has not finished talking; only the first is flying on a clearance
// nobody gave them. So a wrong element is corrected on the radio by saying that
// element right, and a missing one is asked for — and neither reads the pilot
// their whole clearance a second time.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Clearance == nil {
		// Nothing outstanding to read back. Delivery does not guess what the
		// pilot is repeating.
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

	// After a correction the readback owed is the correction's. "Negative,
	// climb and maintain one two thousand" is answered "climb and maintain one
	// two thousand" — out of Ottawa it was, as "initial climb 12000" — and
	// checking that against the whole clearance found no squawk in it and asked
	// for one. The rest of the clearance was already read back; the correction
	// is what was said since.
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
		// "Read back altitude" is answered with the altitude, and flown out of
		// Montreal that answer — "initial climb 12,000" — was checked against
		// the whole clearance, found no squawk in it, and asked for the squawk
		// the pilot had read back a minute before.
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
			// Left out, but not something this facility needs back. Said
			// wrongly outranks not said, so a verdict naming a missing element
			// found nothing said wrongly; and an element off the must-come-back
			// list being absent is a complete readback, not an incomplete one.
			// Flown out of Montreal, a full readback was refused for a missing
			// "altitude" — the model had read the altimeter as one — though
			// the Canadian order asks for the code alone.
			return m.readBackCorrectly(ctx, rec, input, clearance)
		}
		switch {
		case !known:
			// Something is wrong and Delivery cannot tell which element. It
			// will not read the whole clearance back at a pilot on the strength
			// of that — 4-2-5's amendment procedure is for an amendment — and it
			// will not accept a readback the console could not verify either.
			return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
		case verdict.Missing:
			return m.askBack(rec, input, clearance, wrong)
		default:
			return m.correct(rec, input, clearance, wrong, verdict.Heard)
		}
	}
	if verdict.Result != readback.Correct {
		// The console does not know. A provider that failed, timed out or
		// answered below the confidence gate has not said this readback was
		// wrong, and a clearance is not confirmed on a guess in either
		// direction. The readback timer is still running, so this stays bounded.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	return m.readBackCorrectly(ctx, rec, input, clearance)
}

// readBackCorrectly is the end of a clearance's readback: confirmed, and the
// pilot sent to Ground.
func (m *Module) readBackCorrectly(ctx context.Context, rec *recorder, input contract.Input, clearance Clearance) (contract.Outcome, error) {
	rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: clearance.ID, ReadBack: true, At: input.Since()})
	return m.handToGround(ctx, rec, input, clearance, true)
}

// handoffOwed is a clearance read back whose "contact Ground" the pilot never
// heard: the cockpit said it did not play, and the reducer kept the aircraft
// here. Nothing else leaves a read-back clearance with Delivery, because the
// readback is where the handoff is made.
func (s *State) handoffOwed() bool {
	return s.Clearance != nil && s.Clearance.ReadBack && !s.HandedToGround
}

// handToGround sends the pilot to Ground, or confirms the readback where the
// field publishes nobody to send them to. Coordinating tells Ground the
// aircraft is coming, which is said once: a repeat of the words for a pilot who
// did not hear them is the same handoff, not a second one.
func (m *Module) handToGround(ctx context.Context, rec *recorder, input contract.Input, clearance Clearance, coordinate bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	channel, published := m.positionsFor(ctx, input, contract.RoleGround)
	if published == 0 {
		// This field publishes no Ground position at all, so there is nobody to
		// send the pilot to. Confirming the readback is the whole of what
		// Delivery has to say.
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign),
			cancelReadbackTimer(clearance.ID))
	}
	rec.Add(eventHandedToGround, handedToGround{FrequencyHz: channel})
	// A pilot who never hears the frequency is still on this one, and an
	// aircraft this controller has stopped working is an aircraft nobody is.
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

// mustComeBack is the part of the readback rule that is the facility's and not
// the words'.
//
// The code is always on it: it is the element with a consequence for everybody
// else, because a clearance issued to a code nobody is squawking belongs to no
// aircraft on any radar, and it is the one the console can check against the
// transponder afterwards.
//
// The level is on it conditionally, and the condition is the order the field
// works to. Under the FAA order every item read back must be correct and an
// item never read back is not one. Under the Canadian one the code is the
// acknowledgement and the level comes back only when it was amended (TC AIM
// 2026-1 RAC 6.1). Under climb-via there is nothing to read back at all: no
// altitude was assigned, and the level in the clearance is one to expect.
//
// The limit and the procedure are on neither list. Both orders ask a controller
// to ensure that what was read back is correct (7110.65BB 2-4-3); neither makes
// a readback incomplete for leaving out the airport it is going to, and a pilot
// who does not name it has not said anything wrong.
func mustComeBack(clearance Clearance, profile Profile) []string {
	must := []string{string(elementSquawk)}
	if clearance.assigned() > 0 && !clearance.PublishedClimb && !clearance.ClimbVia &&
		(profile.AltitudeMustBeReadBack || clearance.Amended) {
		must = append(must, string(elementAltitude))
	}
	return must
}

// elementNamed is the model's word for what went wrong, resolved to one of
// Delivery's own elements.
//
// It is a translation and not a parse: what Delivery does about a wrong element
// is say that element correctly, and it can only do that for the elements it
// issued. A name it does not recognise is not a licence to guess which part of
// the clearance the pilot got wrong.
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

// correctionFor is one element of the standing clearance, said correctly.
//
// The element and not the clearance. That is the phraseology a controller
// actually uses ("negative, squawk one five four one") and it is the cheaper
// thing to put on a shared frequency: a pilot who got one digit wrong does not
// need the whole clearance a second time, and reading it to them makes the next
// readback longer and likelier to go wrong again.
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

// correct says the one element the pilot got wrong.
//
// The clearance is unchanged — the same limit, the same level, the same code —
// but it goes out under a new transmission, so this correction's own delivery
// and its own readback are tracked separately from the one that was misheard.
func (*Module) correct(rec *recorder, input contract.Input, clearance Clearance, wrong element, heard string) (contract.Outcome, error) {
	said := correctionFor(clearance, wrong)
	if said == nil {
		// An element with nothing to say about it. Delivery asks rather than
		// transmitting an empty correction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	rec.Add(eventReadbackRejected, readbackRejected{
		ID: clearance.ID, Element: string(wrong),
		Expected: expectedValue(clearance, wrong), Heard: heard,
	})
	reissued := clearance
	reissued.ID = input.TransmissionID()
	reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
	reissued.Corrected = string(wrong)
	reissued.AskedFor = ""
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: reissued})
	// The aircraft already has this clearance — it read it back, wrongly. If
	// the correction never arrives they still have it, and withdrawing it would
	// take away a clearance the pilot heard and wrote down over one digit.
	rec.awaiting(input, pendingReplacement, &clearance)
	return rec.speak(input, categoryFor(clearance.Rules),
		correctionWords(input.Flight.Callsign, said))
}

// expectedValue is what Delivery actually issued for this element.
//
// It comes from the clearance rather than from the verdict, because the console
// knows what it said and the model is only reading. The rejection event is a
// record of a real difference and both halves of it should be facts.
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

// askBack is an element that had to come back and did not.
//
// Nothing is reissued and nothing is withdrawn: the clearance stands exactly as
// it was, and the pilot is asked for the part of it they have not said. The old
// behaviour here was to answer "negative" and read the clearance again, which
// told a pilot who had done nothing wrong that they had.
//
// Bounded, because a model that never finds an element would otherwise ask
// forever. Past the bound the readback is left incomplete and recorded as such
// rather than accepted: 2-4-3 wants the items read back to be correct, and an
// item never read back is not one. The clearance stands — the aircraft has it
// and is on the ground — but nothing downstream may read it as acknowledged.
func (*Module) askBack(rec *recorder, input contract.Input, clearance Clearance, want element) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if clearance.Asked >= maxReadbackAsks {
		rec.Add(eventReadbackIncomplete, readbackIncomplete{
			ID: clearance.ID, Element: string(want), Abandoned: true,
		})
		// Roger is what this is: the transmission was received. It is not
		// "readback correct", because it was not.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign),
			cancelReadbackTimer(clearance.ID))
	}
	rec.Add(eventReadbackIncomplete, readbackIncomplete{
		ID: clearance.ID, Element: string(want),
	})
	rec.awaiting(input, pendingReadbackPrompt, nil)
	return rec.speak(input, contract.CategoryAdvisory, readBackWords(callsign, want))
}

// squawkReport is the pilot saying what they are squawking, which is the answer
// to a question Delivery asks when the transponder does not match.
//
// It is not a readback and does not go through one. The pilot is reporting a
// fact about their aeroplane rather than repeating an instruction, and the
// answer is a comparison against the assigned code and nothing else.
func (m *Module) squawkReport(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	heard := spokenCode(judged.Slot("squawk"))
	if state.Clearance == nil || heard == "" {
		// A code reported against no clearance is acknowledged and decides
		// nothing. Delivery did not assign it.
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
		// The answer to "negative, squawk one three four six" is the code, and
		// it completes the readback. Flown at CYYZ, it was answered "roger":
		// the clearance was never confirmed and the pilot was never sent to
		// Ground. The answer to "read back squawk" is the same answer, and
		// flown out of Montreal it was answered "roger" too.
		return m.readBackCorrectly(ctx, rec, input, clearance)
	}
	return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
}

// spokenCode reduces a transcribed transponder code to its four digits. A code
// with any other number of digits is not a code, and comparing it against the
// assigned one would accept "four two three" as "four two three one".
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
