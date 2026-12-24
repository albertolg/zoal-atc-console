package ground

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Ground applies to every transmission
// this package builds, and it is the shared one: what has to come back is
// decided by what kind of thing was said, not by the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback is where Ground finds out whether the pilot has what it gave them.
//
// Two questions are asked and they are different questions. Whether the pilot
// said the instruction back is the shared readback package's, compared against
// the words Ground actually transmitted. Whether the pilot said who they are is
// Ground's own, because it is not a comparison with anything: FAA 4-2-3 wants
// the aircraft's callsign on the readback so that a correct readback from the
// wrong aeroplane is not mistaken for this one complying, and no instruction
// contains it.
//
// The identity question is asked first. A readback that is right about the
// taxiway and belongs to somebody else is not this aircraft's readback, and
// accepting it would release a hold short nobody is holding at.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign

	if state.SpacingHeld != "" {
		// Stopped behind traffic on the way. What is outstanding is the hold,
		// not the taxi the pilot read back long before it.
		return m.spacingReadback(ctx, rec, stateVersion, input, judged)
	}
	if state.Taxi == nil {
		if state.heldForTraffic() {
			return m.holdReadback(ctx, rec, state, stateVersion, input, judged)
		}
		if passedHere(state, input) {
			// Of something the other seat said, such as "remain this frequency".
			return rec.Silent("ground_not_its_readback")
		}
		// Nothing outstanding to read back. Ground does not guess what the
		// pilot is repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	instruction := *state.Taxi

	if state.RouteWatch.stopOutstanding() {
		// The last thing said was the guard's "hold position", not the taxi.
		// Checked against a taxi not yet read back, "holding position" was a
		// wrong readback of it, corrected with the route they are off.
		return rec.Silent("ground_runway_alert_read_back")
	}
	if instruction.ReadBack {
		// Already read back and confirmed. Saying it again is a pilot being
		// thorough, not a second readback to mark: at CYUL "continue taxi to
		// gate 12" after "readback correct" was checked again, found short of
		// the route, and answered "negative" with the whole taxi.
		return rec.Silent("ground_already_read_back")
	}

	if spokenBefore(input, instruction) {
		// Said before this instruction existed, so it is not a readback of
		// it. At CYYZ two consoles worked two of the pilot's turns at once:
		// "crossed runway 15L on Romeo" lost the race to the turn after it,
		// was judged again against the taxi that turn produced, and was told
		// "negative" about an instruction issued after the pilot spoke. The
		// newer instruction is already the answer to them.
		return rec.Silent("ground_turn_predates_instruction")
	}

	// The words first and the callsign after. Out of Tokyo a readback cut off
	// at "…Charlie one, H" had lost both the hold short and the callsign, and
	// was answered "verify callsign" twice: the lesser of the two, about the
	// aircraft that had plainly just been given the taxi (G63).
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleGround,
		Instruction: readback.Instruction{
			Text: instruction.Text, Must: taxiMustComeBack(instruction),
		},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	if verdict.Result == readback.Correct && input.Transcript != nil {
		// The one route error the model reads past: a taxiway left out.
		if heard, dropped := droppedTaxiways(instruction.Route, input.Transcript.Text); dropped &&
			!repeatsRoute(instruction.Text, input.Transcript.Text) {
			verdict.Result, verdict.Element = readback.Incorrect, "taxi_route"
			verdict.Expected, verdict.Heard = strings.Join(instruction.Route, " "), heard
		}
	}

	switch verdict.Result {
	case readback.Correct:
		if issue := identityReadbackIssue(m.telephony, input, judged); issue != nil {
			// Right words, and no callsign: a correct readback from another
			// aeroplane is not this one complying (4-2-3).
			rec.Add(eventReadbackRejected, readbackRejected{
				ID: instruction.ID, Element: issue.Element, Expected: issue.Expected,
			})
			return rec.speak(input, contract.CategorySayAgain,
				verifyCallsignWords(callsign, slot(judged, "callsign")))
		}
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: instruction.ID, ReadBack: true})
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign),
			cancelReadbackTimer(instruction.ID))

	case readback.Incorrect:
		if outcome, resumed, err := m.resumePastHold(ctx, rec, instruction, input); resumed || err != nil {
			return outcome, err
		}
		if verdict.Missing && holdShortElement(verdict.Element) && instruction.HoldShort != "" {
			// The hold short left out. FAA JO 7110.65 3-7-2 b: "read back hold
			// short instructions" — the one element the pilot may not drop,
			// asked for by name rather than with the whole taxi again.
			rec.Add(eventReadbackRejected, readbackRejected{
				ID: instruction.ID, Element: "hold_short", Expected: instruction.HoldShort,
			})
			words := readBackHoldShortWords(callsign)
			return rec.speak(input, contract.CategoryInstruction, words,
				readbackTimer(instruction.ID, input.Since(), words))
		}
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: instruction.ID, Element: verdict.Element,
			Expected: verdict.Expected, Heard: verdict.Heard,
		})
		reissued := instruction
		reissued.ID = input.TransmissionID()
		reissued.Heard, reissued.ReadBack, reissued.Holding, reissued.Reminders = false, false, false, 0
		reissued.IssuedAtTurn = input.Flight.TurnsCaptured
		rec.Add(eventTaxiIssued, taxiIssued{Instruction: reissued})
		// What is said back is Ground's own instruction and never the model's
		// account of it. The clock allows for what is actually said, which is
		// the correction and the whole instruction inside it rather than the
		// instruction alone.
		corrected := correctionWords(callsign, instruction.Words())
		return rec.speak(input, contract.CategoryInstruction, corrected,
			cancelReadbackTimer(instruction.ID),
			readbackTimer(reissued.ID, input.Since(), corrected))

	default:
		// The console does not know. A model that failed, timed out or answered
		// below the confidence gate has not said the readback was wrong, and a
		// taxi instruction is not confirmed on a guess in either direction. The
		// readback timer is still running, so this stays bounded.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// holdReadback is the pilot reading back "hold position", the only instruction
// outstanding when a taxi request was stopped for traffic.
//
// At CYYZ DAL114 was told to hold position and said "Roger, we'll hold
// position, Delta Alpha Lima 114" — twice — and was told "say again" both
// times, because Ground only knew how to check a readback of a taxi
// instruction. It is checked like one, against the hold itself: a pilot who
// read back a route they were never given has not acknowledged a hold. A hold
// read back correctly needs no answer; one read back wrong is said again.
func (m *Module) holdReadback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if issue := identityReadbackIssue(m.telephony, input, judged); issue != nil {
		return rec.speak(input, contract.CategorySayAgain,
			verifyCallsignWords(callsign, slot(judged, "callsign")))
	}
	hold := holdForTrafficWords(callsign, state.HeldForTraffic)
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleGround,
		Instruction:  readback.Instruction{Text: hold.In(contract.LanguageEnglish)},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventHoldReadBack, holdReadBack{})
		return rec.Silent("ground_hold_read_back")
	case readback.Incorrect:
		return rec.speak(input, contract.CategoryInstruction, correctionWords(callsign, hold))
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// spacingReadback is the pilot reading back the hold Ground gave them behind
// traffic while they were taxiing. Out of Hanoi AC21 was told "hold position,
// B752 ahead" and answered "hold position, Air Canada 21", which reached the
// console as "Hope position Air Canada 21." and was stood by and then asked for
// its request (G67). It is checked against the hold, as the hold for traffic
// before a taxi is.
func (m *Module) spacingReadback(ctx context.Context, rec *recorder, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if issue := identityReadbackIssue(m.telephony, input, judged); issue != nil {
		return rec.speak(input, contract.CategorySayAgain,
			verifyCallsignWords(callsign, slot(judged, "callsign")))
	}
	hold := address(callsign, line("hold_position"))
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleGround,
		Instruction:  readback.Instruction{Text: hold.In(contract.LanguageEnglish)},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventHoldReadBack, holdReadBack{})
		return rec.Silent("ground_spacing_hold_read_back")
	case readback.Incorrect:
		return rec.speak(input, contract.CategoryInstruction, correctionWords(callsign, hold))
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// resumePastHold is the taxi picked up from beyond a hold short the aircraft has
// already gone through.
//
// A readback that leaves out the hold short is normally corrected with the
// whole instruction again. But when surveillance puts the aircraft on the far
// side of that runway, the pilot is not wrong about where they are: restating
// "hold short of runway one five right" to an aeroplane already across it asks
// for something that cannot be done, and "negative" tells a pilot who reported
// their position accurately that they did not. Replaying AC21, Tower handed the
// aircraft back after 15L with a hold short of 15R, the pilot crossed 15R while
// still changing to Ground, and reported it; Ground answered "negative" and the
// hold short again.
//
// So the hold is spent, and what is said is the rest of the route from there —
// the same remainder a hand-back from Tower produces, stopping where the route
// meets the next runway. The crossing itself was Tower's pavement and is not
// this position's to adjudicate.
func (m *Module) resumePastHold(ctx context.Context, rec *recorder, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	if strings.TrimSpace(instruction.HoldShort) == "" {
		return contract.Outcome{}, false, nil
	}
	field, _ := m.field(ctx, input)
	if field == nil || !pastHold(field, instruction, input.World.Ownship) {
		return contract.Outcome{}, false, nil
	}
	crossed := instruction.HoldShort
	next := nextHoldAfter(field, State{Taxi: &instruction}, crossed)
	words := continueTaxiWords(input.Flight.Callsign, instruction, next)
	rec.Add(eventTaxiResumed, taxiResumed{
		Crossed: crossed, NextHoldShort: next,
		TransmissionID: input.TransmissionID(), Phrase: contract.PhraseOf(words),
		IssuedAtTurn: input.Flight.TurnsCaptured,
	})
	outcome, err := rec.speak(input, contract.CategoryInstruction, words,
		cancelReadbackTimer(instruction.ID),
		readbackTimer(input.TransmissionID(), input.Since(), words))
	return outcome, true, err
}

// pastHold reports that the aircraft is on the route beyond every hold line for
// the runway it was told to hold short of, and clear of that runway.
func pastHold(field *diagram, instruction TaxiInstruction, position contract.AircraftState) bool {
	last := -1
	for i, id := range instruction.Path {
		if node, found := field.nodes[id]; found && node.Kind == contract.SurfaceRunwayHold &&
			samePavement(field, node.Runway, instruction.HoldShort) {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	// Placed on the route by the leg it is on rather than the node it is
	// nearest: taxiway legs run for hundreds of metres, and at CYYZ the
	// aircraft that reported this was 262 m from the closest node on a leg it
	// was plainly taxiing down.
	leg, nearest := -1, math.Inf(1)
	for i := 0; i+1 < len(instruction.Path); i++ {
		from, fromFound := field.nodes[instruction.Path[i]]
		to, toFound := field.nodes[instruction.Path[i+1]]
		if !fromFound || !toFound {
			continue
		}
		if meters := metersToSegment(position.LatitudeDeg, position.LongitudeDeg, from, to); meters < nearest {
			leg, nearest = i, meters
		}
	}
	if leg < last || nearest > locatedMeters {
		return false
	}
	runway, known := field.surface.FindRunway(instruction.HoldShort)
	if !known {
		return false
	}
	away, measurable := metersFromRunway(runway, position)
	return measurable && away > incursionClearMeters
}

// spokenBefore reports that the pilot's transmission was made before this
// instruction was issued.
func spokenBefore(input contract.Input, instruction TaxiInstruction) bool {
	if input.Transcript == nil || input.Transcript.Ordinal == 0 || instruction.IssuedAtTurn == 0 {
		return false
	}
	return input.Transcript.Ordinal <= instruction.IssuedAtTurn
}

// taxiMustComeBack is the part of a taxi readback that is a rule rather than a
// reading of the words.
//
// The route is on it, and so is the hold short whenever there is one: the
// hold short keeps an aircraft off a runway, and the route is where it is
// cleared to go. A pilot may drop the filler words and say the taxiways without
// "via", but not leave taxiways out. ACA122 at CYYZ on 14 November was given
// "Echo Yankee, Echo, Victor", read back "Echo Yankee, Victor", and heard
// "readback correct" — confirming a route nobody had cleared.
func taxiMustComeBack(instruction TaxiInstruction) []string {
	must := []string{"taxi_route"}
	if strings.TrimSpace(instruction.HoldShort) != "" {
		must = append(must, "hold_short")
	}
	return must
}

// readbackIssue is a difference between what Ground issued and what the pilot
// said back. Only the identity rule produces one now; the rest of the
// comparison is the shared readback package's.
type readbackIssue struct {
	Element  string
	Expected string
}

// identityReadbackIssue enforces FAA 4-2-3: a readback carries the aircraft's
// callsign, so a correct readback from the wrong aeroplane is not mistaken for
// this one complying.
//
// The evidence is what the pilot said, not what the model pulled out of it. An
// extracted slot is the model's summary of the transmission and a missing slot
// means only that it did not fill one in; the transcript is the pilot. This
// distinction is the whole bug: a pilot read back "taxi to runway zero seven
// via Bravo, Charlie, hold short of runway three two, AC21" — callsign and all
// — and the model returned the route and the hold short without a callsign
// slot, so Ground asked a pilot who had just identified themselves to verify
// their callsign, and went on asking.
//
// Absence of extraction is not absence of speech.
func identityReadbackIssue(telephony contract.Telephony, input contract.Input, judged judgement) *readbackIssue {
	known := strings.TrimSpace(input.Flight.Callsign)
	if known == "" {
		return nil
	}
	if strings.TrimSpace(slot(judged, "callsign")) != "" {
		return nil
	}
	if spokenIn(telephony, input, known) {
		return nil
	}
	return &readbackIssue{
		Element: "callsign", Expected: input.Flight.Callsign,
	}
}

// spokenIn reports whether a callsign is in what the pilot actually said.
//
// It compares the reduced forms, so "AC21", "AC 21" and "Alpha Charlie two one"
// are one callsign however the transcriber wrote them down, and it slides the
// comparison along the transmission because a callsign sits wherever the pilot
// put it — the front of a request, the end of a readback.
//
// It is deliberately a containment test rather than a parse. Ground is not
// deciding who is calling here; it already knows which flight this turn came
// from. The only question is whether the pilot identified themselves, and a
// stricter test would fail the transmissions this exists to accept.
func spokenIn(telephony contract.Telephony, input contract.Input, callsign string) bool {
	if input.Transcript == nil {
		return false
	}
	wanted := contract.ReduceCallsign(callsign)
	if wanted == "" {
		return false
	}
	return contract.SaysCallsign(telephony, input.Transcript.Text, callsign)
}

// holdShortElement is the readback check naming the hold short, however it
// wrote the name.
func holdShortElement(element string) bool {
	element = strings.ToLower(strings.TrimSpace(element))
	return strings.Contains(element, "hold")
}
