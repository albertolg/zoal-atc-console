package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the shared category rule: what has to be read back
// depends on the kind of transmission, not on the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// alertReadBack reports a safety alert that gave a level, which is an
// instruction and owed a readback. One without a level asks nothing of the
// pilot.
func alertReadBack(category contract.TransmissionCategory, elements []contract.Element) bool {
	return category == contract.CategorySafetyAlert && len(elements) > 0
}

// readback checks the pilot's readback against the instruction outstanding. A
// correct one is answered with silence.
//
// The shared readback package compares what went out with what came back. This
// role decides only what to do about the verdict: the correction, the reissue
// and the timer.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if assigned := state.Assigned; assigned != nil && !assigned.ReadBack {
		return m.assignmentReadback(ctx, rec, *assigned, stateVersion, input)
	}
	if state.Approach == nil {
		if assigned := state.Assigned; assigned != nil {
			// Already read back and said again: the pilot is asking whether it
			// was heard. "Say again" would only make them repeat it once more,
			// so it is checked and answered.
			return m.repeatedReadback(ctx, rec, *assigned, stateVersion, input)
		}
		// This position has given nothing that could be read back.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	clearance := *state.Approach
	if clearance.ReadBack {
		// Already read back, so this is a report rather than a readback: Tower
		// where the aircraft is established, a roger otherwise.
		return m.establishedReport(ctx, rec, state, input)
	}

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleApproach,
		Instruction:  readback.Instruction{Text: clearance.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}

	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: clearance.ID, ReadBack: true, At: input.Since()})
		return rec.Silent("approach_readback_correct", readbacks.Cancel(clearance.ID))

	case readback.Incorrect:
		if clearanceWaiting(state, input) {
			return rec.Silent("approach_readback_of_an_earlier_instruction")
		}
		rec.Add(eventReadbackRejected, clearance.rejected(verdict.Heard))
		reissued := clearance.reissued(input)
		rec.Add(eventApproachCleared, approachCleared{Clearance: reissued})
		return rec.instruct(input, contract.CategoryClearance,
			correctionWords(callsign, clearance.Words()), clearance.elements(),
			readbacks.Arm(reissued.ID, input.Since()))

	default:
		// The console does not know. A model that failed, timed out or
		// answered below the confidence gate has not said the readback was
		// wrong, so the clearance is not reissued. The clock starts again,
		// because a reminder now would talk over the pilot's answer.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(clearance.ID, input.Since()))
	}
}

// reissued is the clearance as said again in this transmission, waiting to be
// heard and read back afresh.
func (c *Clearance) reissued(input contract.Input) Clearance {
	again := *c
	again.ID = input.TransmissionID()
	again.Heard, again.ReadBack, again.Reminders = false, false, 0
	return again
}

// rejected is a readback that did not match the clearance.
func (c *Clearance) rejected(heard string) readbackRejected {
	return readbackRejected{ID: c.ID, Expected: c.Runway, Heard: heard}
}

// repeatedReadback answers a readback of an assignment already read back. A
// right one gets "readback correct", so the pilot knows it was heard. One with
// a different value gets the assignment again, as a correction wanting its own
// readback. One that only leaves something out, or that the check cannot
// judge, gets nothing: the whole of it has already come back.
func (m *Module) repeatedReadback(ctx context.Context, rec *recorder, assigned Assignment, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleApproach,
		Instruction:  readback.Instruction{Text: assigned.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch {
	case verdict.Result == readback.Correct:
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(input.Flight.Callsign))
	case verdict.Result == readback.Incorrect && !verdict.Missing:
		rec.Add(eventReadbackRejected, readbackRejected{ID: assigned.ID, Heard: verdict.Heard})
		reissued := assigned
		reissued.ID = input.TransmissionID()
		reissued.ReadBack = false
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(input.Flight.Callsign, assigned.Words()),
			readbacks.Arm(reissued.ID, input.Since()))
	default:
		return rec.Silent("approach_repeated_readback")
	}
}

// assignmentReadback checks a readback against the latest assignment, which is
// newer than any approach clearance and so the one being read back.
func (m *Module) assignmentReadback(ctx context.Context, rec *recorder, assigned Assignment, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleApproach,
		Instruction:  readback.Instruction{Text: assigned.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: assigned.ID, ReadBack: true})
		return rec.Silent("approach_altitude_read_back", readbacks.Cancel(assigned.ID))
	case readback.Incorrect:
		reissued := assigned
		reissued.ID = input.TransmissionID()
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(callsign, assigned.Words()),
			readbacks.Cancel(assigned.ID), readbacks.Arm(reissued.ID, input.Since()))
	default:
		// The clock starts again: a reminder now would talk over the pilot's
		// answer.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(assigned.ID, input.Since()))
	}
}

// awaitingReadback is an instruction still waiting to be read back, which a new
// heading would talk over.
func awaitingReadback(state State) bool {
	return state.Assigned != nil && !state.Assigned.ReadBack
}

// outstandingReadback is an instruction or a clearance this position is still
// waiting to hear back.
func outstandingReadback(state State) bool {
	return awaitingReadback(state) || (state.Approach != nil && !state.Approach.ReadBack)
}
