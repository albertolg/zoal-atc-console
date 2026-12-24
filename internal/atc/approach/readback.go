package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Approach applies to every transmission
// this package builds, and it is the shared one: what has to come back is
// decided by what kind of thing was said, not by the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// alertReadBack reports a safety alert that gave a level: an instruction as
// well as a warning, and owed a readback like any other. One without a level
// asks nothing of the pilot.
func alertReadBack(category contract.TransmissionCategory, elements []contract.Element) bool {
	return category == contract.CategorySafetyAlert && len(elements) > 0
}

// readback is where Approach finds out whether the pilot has the clearance it gave
// them. A correct readback is answered with silence.
//
// What is compared is the transmission that went out against the transmission
// that came back, and that comparison is the shared readback package's. This
// role decides only what to do about the answer: Approach owns the correction,
// the reissue and the timer, and owns them the same way whether the readback
// was one element or twenty.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if assigned := state.Assigned; assigned != nil && !assigned.ReadBack {
		return m.assignmentReadback(ctx, rec, *assigned, stateVersion, input)
	}
	if state.Approach == nil {
		if assigned := state.Assigned; assigned != nil {
			// Read back already, and said again: the pilot is asking whether
			// it was heard. "Say again" asks for it a third time, and out of
			// Ottawa on 20 November Departure went round that loop with AC42
			// (Departure P54). It is checked against what was said, and
			// answered.
			return m.repeatedReadback(ctx, rec, *assigned, stateVersion, input)
		}
		// Nothing this position has said is there to be repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	clearance := *state.Approach
	if clearance.ReadBack {
		// Read back already. Into Chengdu "established on the localizer 20R"
		// came after a correct readback of the clearance, was judged a
		// readback, was checked against that clearance again, and was told
		// "negative" with the whole clearance repeated (A36). With nothing
		// outstanding it is a report, answered as one: Tower where the
		// aircraft is established, a roger otherwise.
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
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: clearance.ID, ReadBack: true})
		return rec.Silent("approach_readback_correct", readbacks.Cancel(clearance.ID))

	case readback.Incorrect:
		rec.Add(eventReadbackRejected, clearance.rejected(verdict.Heard))
		reissued := clearance.reissued(input)
		rec.Add(eventApproachCleared, approachCleared{Clearance: reissued})
		return rec.speak(input, contract.CategoryClearance,
			correctionWords(callsign, clearance.Words()),
			readbacks.Arm(reissued.ID, input.Since()))

	default:
		// The console does not know. A model that failed, timed out or answered
		// below the confidence gate has not said the readback was wrong, and
		// treating it as wrong reissues a clearance the pilot already has every
		// time the provider is slow. Asking is the safe answer, and the
		// readback timer is still running, so this stays bounded.
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(clearance.ID, input.Since()))
	}
}

// reissued is an approach clearance said again in this transmission, and waiting to be
// heard and read back as if it had never been.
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

// repeatedReadback answers a readback of an assignment already read back:
// "readback correct" where it is right, so the pilot knows it was heard; the
// assignment again, as a correction wanting its own readback, where it says a
// different value; and nothing where it only leaves something out, because
// the whole of it has already come back, or where the check cannot say.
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

// assignmentReadback checks a readback against the altitude given after the
// approach clearance, which is the newer instruction and the one being read.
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
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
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
