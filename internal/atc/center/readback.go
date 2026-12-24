package center

import (
	"context"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Center applies to every transmission
// this package builds, and it is the shared one: what has to come back is
// decided by what kind of thing was said, not by the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// alertReadBack reports a safety alert that told the aircraft to move: an
// instruction as well as a warning, and owed a readback like any other. One
// that only points at the traffic asks nothing of the pilot.
func alertReadBack(category contract.TransmissionCategory, elements []contract.Element) bool {
	return category == contract.CategorySafetyAlert && len(elements) > 0
}

// readback is where Center finds out whether the pilot has the level it gave
// them. A correct readback is answered with silence.
//
// What is compared is the transmission that went out against the transmission
// that came back, and that comparison is the shared readback package's. This
// role decides only what to do about the answer: Center owns the correction,
// the reissue and the timer, and owns them the same way whether the readback
// was one element or twenty.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Assigned == nil && state.ArrivalClearance == nil && state.DirectClearance == nil {
		// Nothing outstanding to read back. Center does not guess what the
		// pilot is repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	// So is a direct, and it is checked against itself when it is the newest
	// thing said.
	if direct := state.DirectClearance; direct != nil && !direct.ReadBack && state.LastIssued == direct.ID {
		return m.arrivalReadback(ctx, rec, stateVersion, input, *direct)
	}
	// The arrival is an instruction of its own. "Cleared via the HABBS seven
	// arrival" read back was checked against flight level three three zero —
	// a climb given and read back half an hour earlier — and answered
	// "negative, climb and maintain flight level three three zero", twice.
	if arrival := state.ArrivalClearance; arrival != nil && !arrival.ReadBack &&
		(state.LastIssued == arrival.ID || state.Assigned == nil || state.Assigned.ReadBack) {
		return m.arrivalReadback(ctx, rec, stateVersion, input, *arrival)
	}
	if state.Assigned == nil || state.Assigned.ReadBack {
		if direct := state.DirectClearance; direct != nil && !direct.ReadBack {
			return m.arrivalReadback(ctx, rec, stateVersion, input, *direct)
		}
		// Everything this position said has come back already. A pilot saying
		// it again is asking whether it was heard, and silence leaves them
		// asking: out of Ottawa on 20 November Departure's silence, then its
		// "say again", had AC42 reading the same climb back three times
		// (Departure P54).
		return m.repeatedReadback(ctx, rec, state, stateVersion, input)
	}
	assignment := *state.Assigned

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleCenter,
		Instruction:  readback.Instruction{Text: assignment.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}

	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: assignment.ID, ReadBack: true})
		return rec.Silent("center_readback_correct", readbacks.Cancel(assignment.ID))

	case readback.Incorrect:
		if state.ViaSuspended {
			// The level being read back wrong is one that only ever stood in
			// for the arrival while traffic passed. With the traffic clear the
			// arrival is the answer, not the level again: into Miami "descend
			// via arrival" was answered "negative, descend and maintain flight
			// level three three zero" twice, minutes after the A320 had gone.
			if outcome, cleared, err := m.descendVia(ctx, rec, state, input); cleared || err != nil {
				return outcome, err
			}
		}
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: assignment.ID, Expected: fmt.Sprint(assignment.AltitudeFt), Heard: verdict.Heard,
		})
		reissued := assignment
		reissued.ID = input.TransmissionID()
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(callsign, assignment.Words()),
			readbacks.Arm(reissued.ID, input.Since()))

	default:
		// The console does not know. A model that failed, timed out or answered
		// below the confidence gate has not said the readback was wrong, and
		// treating it as wrong reissues a level the pilot already has every
		// time the provider is slow. Asking is the safe answer, and the
		// readback timer is still running, so this stays bounded.
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(assignment.ID, input.Since()))
	}
}

// repeatedReadback answers a readback of what was already read back, checked
// against the newest thing said: "readback correct" where it is right; the
// instruction again where it says a different value; and nothing where it
// only leaves something out, because the whole of it has already come back,
// or where the check cannot say.
func (m *Module) repeatedReadback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	var said Instruction
	level := false
	for _, candidate := range []*Instruction{state.DirectClearance, state.ArrivalClearance} {
		if candidate != nil && candidate.ID == state.LastIssued {
			said = *candidate
		}
	}
	if said.ID == "" {
		if state.Assigned == nil {
			return rec.Silent("center_already_read_back")
		}
		said, level = Instruction{ID: state.Assigned.ID, Phrase: state.Assigned.Phrase}, true
	}
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleCenter,
		Instruction:  readback.Instruction{Text: said.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch {
	case verdict.Result == readback.Correct:
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign))
	case verdict.Result == readback.Incorrect && !verdict.Missing && level:
		assignment := *state.Assigned
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: assignment.ID, Expected: fmt.Sprint(assignment.AltitudeFt), Heard: verdict.Heard,
		})
		reissued := assignment
		reissued.ID = input.TransmissionID()
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(callsign, assignment.Words()),
			readbacks.Arm(reissued.ID, input.Since()))
	case verdict.Result == readback.Incorrect && !verdict.Missing:
		rec.Add(eventReadbackRejected, readbackRejected{ID: said.ID, Heard: verdict.Heard})
		return rec.speak(input, contract.CategoryClearance, correctionWords(callsign, said.Words()))
	default:
		return rec.Silent("center_already_read_back")
	}
}

// arrivalReadback is the arrival clearance, or a direct, read back: an
// instruction that is not a level.
func (m *Module) arrivalReadback(ctx context.Context, rec *recorder, stateVersion uint64, input contract.Input, arrival Instruction) (contract.Outcome, error) {

	callsign := input.Flight.Callsign
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleCenter,
		Instruction:  readback.Instruction{Text: arrival.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: arrival.ID, ReadBack: true})
		return rec.Silent("center_readback_correct", readbacks.Cancel(arrival.ID))
	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{ID: arrival.ID, Heard: verdict.Heard})
		return rec.speak(input, contract.CategoryClearance, correctionWords(callsign, arrival.Words()))
	default:
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(arrival.ID, input.Since()))
	}
}
