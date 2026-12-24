package oceanic

import (
	"context"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Oceanic applies to every transmission
// this package builds, and it is the shared one: what has to come back is
// decided by what kind of thing was said, not by the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// readback is where Oceanic finds out whether the pilot has the level it gave
// them. It matters more out here than anywhere else in this console:
// there is no radar to notice an aircraft flying a level nobody assigned.
//
// What is compared is the transmission that went out against the transmission
// that came back, and that comparison is the shared readback package's. This
// role decides only what to do about the answer: Oceanic owns the correction,
// the reissue and the timer, and owns them the same way whether the readback
// was one element or twenty.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Assigned == nil {
		// Nothing outstanding to read back. Oceanic does not guess what the
		// pilot is repeating.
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
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventLevelIssued, levelIssued{Level: reissued})
		return rec.speak(input, contract.CategoryInstruction,
			correctionWords(callsign, level.words()),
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
			readbacks.Arm(level.ID, input.Since()))
	}
}
