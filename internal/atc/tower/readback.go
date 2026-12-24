package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the shared category rule plus the one category Tower adds
// to it.
//
// A safety alert is on Tower's list where no other role has it, because Tower's
// is "go around": an instruction to stop an approach, and the one transmission
// on this frequency that must not be assumed heard.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category) || category == contract.CategorySafetyAlert
}

// readback is where Tower finds out whether the pilot has what it gave
// them. A correct readback is answered with silence, which is what a tower
// frequency sounds like: the acknowledgement is the clearance not being
// repeated.
//
// What is compared is the transmission that went out against the transmission
// that came back, and that comparison is the shared readback package's. This
// role decides only what to do about the answer: Tower owns the correction,
// the reissue and the timer, and owns them the same way whether the readback
// was one element or twenty.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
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
		// Read back already, and said again: the pilot is asking whether it
		// was heard. Out of Ottawa on 20 November Departure answered that
		// silence and then "say again", and AC42 read the same climb back
		// three times (Departure P54).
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

// reissued is a clearance said again in this transmission, and waiting to be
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

// crossingReadback is the pilot saying a crossing back.
//
// It is Tower's clearance onto its own pavement and is treated as one: a
// correct readback is answered with silence, a wrong one with the crossing
// again, and one the console could not judge with "say again".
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
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: crossing.Issued, ReadBack: true})
		return rec.Silent("tower_crossing_read_back", readbacks.Cancel(crossing.Issued))
	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: crossing.Issued, Expected: crossing.Runway, Heard: verdict.Heard,
		})
		return rec.speak(input, contract.CategoryClearance, correctionWords(callsign, crossing.Words()))
	default:
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(crossing.Issued, input.Since()))
	}
}

// holdShortReadback is a departure reading back a hold short.
//
// A hold short is an instruction that requires a readback (FAA JO 7110.65
// 3-7-2), and it is not a clearance, so it is not kept as one. Into Hanoi AC21
// was told "hold short of runway one one right, traffic on the runway", read it
// back word for word, and heard "say again": Tower only knew how to check a
// readback of a clearance (T39). It is checked against the hold itself; the
// reason given with it is advice and not part of what has to come back.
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
