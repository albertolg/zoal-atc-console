package ground

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is whether a transmission must be read back, decided by its
// category through the rule every role shares.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback checks whether the pilot has what Ground gave them.
//
// There are two questions. Whether the pilot said the instruction back is the
// shared readback package's, compared against the words Ground transmitted.
// Whether the pilot said who they are is Ground's own: FAA 4-2-3 wants the
// callsign on the readback, so that a correct readback from the wrong aircraft
// is not mistaken for this one complying.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign

	if state.SpacingHeld != "" {
		// Stopped behind traffic on the way, so what is outstanding is the hold
		// and not the taxi.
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
		// Nothing outstanding to read back, and Ground does not guess what the
		// pilot is repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	instruction := *state.Taxi

	if state.RouteWatch.stopOutstanding() {
		// The last thing said was the guard's "hold position", so this is not a
		// readback of the taxi and must not be checked against it.
		return rec.Silent("ground_runway_alert_read_back")
	}
	if instruction.ReadBack {
		// Already confirmed. A pilot repeating it, perhaps only in part, is not
		// making a second readback to be checked.
		return rec.Silent("ground_already_read_back")
	}

	if spokenBefore(input, instruction) {
		// Said before this instruction existed, so it is not a readback of it.
		// Two of a pilot's turns can be worked at once, and the one that loses
		// the race is judged again against the instruction the other produced,
		// which already answers it.
		return rec.Silent("ground_turn_predates_instruction")
	}

	// The words first and the callsign after: a readback cut off before both
	// the hold short and the callsign is asked for the hold short, which
	// matters more.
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
		// The route error the model tends to miss: a taxiway left out.
		if heard, dropped := droppedTaxiways(instruction.Route, input.Transcript.Text); dropped &&
			!repeatsRoute(instruction.Text, input.Transcript.Text) {
			verdict.Result, verdict.Element = readback.Incorrect, "taxi_route"
			verdict.Expected, verdict.Heard = strings.Join(instruction.Route, " "), heard
		} else if input.Transcript.Selection == nil && droppedHolds(instruction, input.Transcript.Text) {
			verdict.Result, verdict.Element, verdict.Missing = readback.Incorrect, "hold_short", true
		}
	}

	switch verdict.Result {
	case readback.Correct:
		if issue := identityReadbackIssue(m.telephony, input, judged); issue != nil {
			// Right words and no callsign (FAA 4-2-3).
			rec.Add(eventReadbackRejected, readbackRejected{
				ID: instruction.ID, Element: issue.Element, Expected: issue.Expected,
			})
			return rec.speak(input, contract.CategorySayAgain,
				verifyCallsignWords(callsign, slot(judged, "callsign")))
		}
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: instruction.ID, ReadBack: true})
		if m.standard(ctx, input) == contract.StandardFAA {
			// FAA JO 7110.65 2-4-3 has the controller make sure a readback is right,
			// and gives nothing to say when it is. A wrong one is
			// still corrected.
			return rec.Silent("ground_readback_correct", cancelReadbackTimer(instruction.ID))
		}
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign),
			cancelReadbackTimer(instruction.ID))

	case readback.Incorrect:
		if outcome, resumed, err := m.resumePastHold(ctx, rec, instruction, input); resumed || err != nil {
			return outcome, err
		}
		if verdict.Missing && holdShortElement(verdict.Element) && instruction.HoldShort != "" {
			// The hold short left out. FAA JO 7110.65 3-7-2 b requires it to be
			// read back, so it is asked for by name rather than with the whole
			// taxi again.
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
		reissued.AskedAt, reissued.IssuedAt = input.Since(), input.Since()
		rec.Add(eventTaxiIssued, taxiIssued{Instruction: reissued})
		// What is said back is Ground's own instruction, never the model's
		// account of it, and the clock allows for the whole correction.
		corrected := correctionWords(callsign, instruction.Words())
		return rec.speak(input, contract.CategoryInstruction, corrected,
			cancelReadbackTimer(instruction.ID),
			readbackTimer(reissued.ID, input.Since(), corrected))

	default:
		// The model failed, timed out or was below the confidence gate, which
		// says nothing about the readback. The readback timer is still running,
		// so this stays bounded.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// holdReadback is the pilot reading back "hold position", the only instruction
// outstanding when a taxi request was stopped for traffic. It is checked
// against the hold itself. A hold read back correctly needs no answer; one read
// back wrong is said again.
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
// traffic while they were taxiing. It is checked against the hold, as
// holdReadback does.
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

// resumePastHold is the taxi picked up from beyond a hold short the aircraft
// has already gone through.
//
// A readback that leaves out the hold short is normally corrected. When
// surveillance puts the aircraft on the far side of that runway, restating the
// hold short asks for something that cannot be done. The hold is spent, and
// what is said is the rest of the route from there, stopping where it meets the
// next runway, as after a hand-back from Tower. The crossing itself is Tower's
// to judge.
func (m *Module) resumePastHold(ctx context.Context, rec *recorder, instruction TaxiInstruction, input contract.Input) (contract.Outcome, bool, error) {
	if strings.TrimSpace(instruction.HoldShort) == "" {
		return contract.Outcome{}, false, nil
	}
	field, _ := m.field(ctx, input)
	if field == nil || !pastHold(field, instruction, input.World.Ownship) {
		return contract.Outcome{}, false, nil
	}
	crossed := instruction.HoldShort
	rest := instruction
	rest.setHolds(holdsAfter(field, &instruction, crossed))
	words := continueTaxiWords(input.Flight.Callsign, rest, runwaysOf(rest.holds()))
	rec.Add(eventTaxiResumed, taxiResumed{
		Crossed: crossed, NextHoldShort: rest.HoldShort, Holds: rest.holds(),
		TransmissionID: input.TransmissionID(), Phrase: contract.PhraseOf(words),
		IssuedAtTurn: input.Flight.TurnsCaptured, At: input.Since(),
	})
	outcome, err := rec.speak(input, contract.CategoryInstruction, words,
		cancelReadbackTimer(instruction.ID),
		readbackTimer(input.TransmissionID(), input.Since(), words))
	return outcome, true, err
}

// pastHold reports that the aircraft is on the route beyond every hold line for
// the runway it was told to hold short of, and clear of that runway.
func pastHold(field *diagram, instruction TaxiInstruction, position contract.AircraftState) bool {
	// The lines before the next hold short, where there is one: the route may
	// come back to this runway.
	path := instruction.Path
	if len(instruction.Later) > 0 {
		if next := slices.Index(path, instruction.Later[0].Line); next >= 0 {
			path = path[:next]
		}
	} else if instruction.atItsOwnCrossing(field) {
		path = path[:slices.Index(path, instruction.DestinationNode)]
	}
	last := -1
	for i, id := range path {
		if node, found := field.nodes[id]; found && node.Kind == contract.SurfaceRunwayHold &&
			samePavement(field, node.Runway, instruction.HoldShort) {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	// Placed on the route by the leg it is on rather than the nearest node,
	// because legs run for hundreds of metres and an aircraft on one can be far
	// from either end.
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

// taxiMustComeBack is the elements a taxi readback must contain: the route, and
// the hold short whenever there is one. A pilot may drop filler words and say
// the taxiways without "via", but may not leave taxiways out.
func taxiMustComeBack(instruction TaxiInstruction) []string {
	must := []string{"taxi_route"}
	if strings.TrimSpace(instruction.HoldShort) != "" {
		must = append(must, "hold_short")
	}
	return must
}

// readbackIssue is a missing or wrong element found by Ground's own identity
// rule. The rest of the comparison is the shared readback package's.
type readbackIssue struct {
	Element  string
	Expected string
}

// identityReadbackIssue enforces FAA 4-2-3: a readback carries the aircraft's
// callsign. The model may leave the callsign slot empty when the pilot did say
// it, so an empty slot is checked against the transcript before the callsign
// counts as missing.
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

// spokenIn reports whether a callsign is in what the pilot actually said, in
// any form and anywhere in the transmission. It is a containment test and not a
// parse: the flight is already known, and the only question is whether the
// pilot identified themselves.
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
