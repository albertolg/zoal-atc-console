package tower

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the shared category rule plus the safety alert, which
// only Tower adds because Tower's is "go around": an instruction that must not
// be assumed heard.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category) || category == contract.CategorySafetyAlert
}

// readback checks what the pilot said back against the clearance as it was
// transmitted. A correct readback is answered with silence. The comparison is
// the shared readback package's; this role owns the correction, the reissue and
// the timer.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.besideLast() {
		return m.besideReadback(ctx, rec, *state.Beside, stateVersion, input)
	}
	if state.Clearance == nil {
		if state.HeldShort != nil {
			return m.holdShortReadback(ctx, rec, state, stateVersion, input)
		}
		if state.GaveWay != nil && !state.GaveWay.ReadBack {
			return m.gaveWayReadback(ctx, rec, *state.GaveWay, stateVersion, input)
		}
		// Nothing outstanding to read back. Tower does not guess what the
		// pilot is repeating.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	clearance := *state.Clearance
	if clearance.ReadBack {
		// Read back already, and said again: the pilot is asking whether it was
		// heard.
		return m.repeatedReadback(ctx, rec, clearance, stateVersion, input)
	}

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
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
		return rec.Silent("tower_readback_correct", readbacks.Cancel(clearance.ID))

	case readback.Incorrect:
		rec.Add(eventReadbackRejected, clearance.rejected(verdict.Heard))
		reissued := clearance.reissued(input)
		rec.Add(eventClearanceIssued, clearanceIssued{Clearance: reissued})
		return rec.speak(input, contract.CategoryClearance,
			correctionWords(callsign, clearance.Words()),
			readbacks.Arm(reissued.ID, input.Since()))

	default:
		// The check could not judge it. A failed or slow model has not said the
		// readback was wrong, and treating it as wrong would reissue a
		// clearance the pilot already has. The pilot is asked again, and the
		// clock restarts so the reminder does not talk over their answer.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(clearance.ID, input.Since()))
	}
}

// reissued is a clearance said again in this transmission, and waiting to be
// heard and read back as if it had never been.
func (c *Clearance) reissued(input contract.Input) Clearance {
	again := *c
	again.ID = input.TransmissionID()
	again.Heard, again.ReadBack, again.Reminders, again.Overdue = false, false, 0, 0
	again.SaidAt, again.OwedSince, again.Repeats, again.Unresolved = input.Since(), time.Time{}, 0, false
	again.Asked, again.Earlier = "", nil
	return again
}

// rejected is a readback that did not match the clearance.
func (c *Clearance) rejected(heard string) readbackRejected {
	return readbackRejected{ID: c.ID, Expected: c.Runway, Heard: heard}
}

// repeatedReadback answers a readback of a clearance already read back:
// "readback correct" where it is right; the clearance again, wanting its own
// readback, where it says a different value, since a takeoff or landing
// clearance read back wrong is never let stand; and nothing where it only
// leaves something out, because the whole of it has already come back, or
// where the check cannot say.
func (m *Module) repeatedReadback(ctx context.Context, rec *recorder, clearance Clearance, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: clearance.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch {
	case verdict.Result == readback.Correct:
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(callsign))
	case verdict.Result == readback.Incorrect && !verdict.Missing:
		rec.Add(eventReadbackRejected, clearance.rejected(verdict.Heard))
		reissued := clearance.reissued(input)
		rec.Add(eventClearanceIssued, clearanceIssued{Clearance: reissued})
		return rec.speak(input, contract.CategoryClearance,
			correctionWords(callsign, clearance.Words()),
			readbacks.Arm(reissued.ID, input.Since()))
	default:
		return rec.Silent("tower_repeated_readback")
	}
}

// crossingReadback is the pilot saying a crossing back. A correct readback is
// answered with silence, a wrong one with the crossing again, and one the
// console could not judge with "say again".
func (m *Module) crossingReadback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	crossing := *state.Crossing
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: crossing.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		m.crossingHeard(ctx, rec, state, input)
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: crossing.Issued, ReadBack: true})
		return rec.Silent("tower_crossing_read_back", readbacks.Cancel(crossing.Issued))
	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: crossing.Issued, Expected: crossing.Runway, Heard: verdict.Heard,
		})
		rec.Add(eventCrossingRepeated, crossingRepeated{ID: input.TransmissionID()})
		out, err := rec.speak(input, contract.CategoryClearance, correctionWords(callsign, crossing.Words()))
		return saidWhileHeld(out, crossing.HoldUntil), err
	default:
		// The clock restarts so the reminder does not talk over the pilot's
		// answer.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(crossing.Issued, input.Since()))
	}
}

// holdShortReadback is a departure reading back a hold short. It requires a
// readback (FAA JO 7110.65 3-7-2) but is not a clearance, so it is kept and
// checked separately. The reason given with the hold is not part of what has to
// come back.
func (m *Module) holdShortReadback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	hold := holdShortWords(callsign, state.HeldShort.Runway, nil)
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: hold.In(contract.LanguageEnglish)},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventHoldShortReadBack, struct{}{})
		return rec.Silent("tower_hold_short_read_back")
	case readback.Incorrect:
		return rec.speak(input, contract.CategoryInstruction, hold)
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}
