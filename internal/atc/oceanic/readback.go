package oceanic

import (
	"context"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Oceanic applies to every transmission
// this package builds. It is the shared rule: what has to come back depends on
// the kind of transmission, not on the role.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback checks the pilot's readback of the assigned level. With no radar,
// nothing else would show an aircraft flying a level nobody assigned.
//
// The shared readback package compares what went out with what came back. This
// role decides what to do about the verdict, and owns the correction, the
// reissue and the timer.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Assigned == nil {
		// Nothing is outstanding, and Oceanic does not guess what the pilot is
		// repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	level := *state.Assigned

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleOceanic,
		Instruction:  readback.Instruction{Text: level.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}

	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: level.ID, ReadBack: true})
		return rec.Silent("oceanic_readback_correct", readbacks.Cancel(level.ID))

	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: level.ID, Expected: fmt.Sprint(level.AltitudeFt), Heard: verdict.Heard,
		})
		reissued := level
		reissued.ID = input.TransmissionID()
		reissued.Heard, reissued.ReadBack, reissued.Reminders, reissued.At = false, false, 0, input.Since()
		rec.Add(eventLevelIssued, levelIssued{Level: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(callsign, level.words()),
			readbacks.Arm(reissued.ID, input.Since()))

	default:
		// The verdict is unknown. A model that failed, timed out or answered
		// below the confidence gate has not said the readback was wrong, so the
		// level is not reissued. The pilot is asked to repeat it, and the
		// readback clock restarts so that a reminder does not follow at once.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(level.ID, input.Since()))
	}
}
