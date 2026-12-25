package departure

import (
	"context"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback applies the shared rule: whether a transmission has to be
// read back depends on its category, not on the role that said it.
func requiresReadback(category contract.TransmissionCategory) bool {
	return readback.Required(category)
}

// alertReadBack reports a safety alert that told the aircraft to move: an
// instruction as well as a warning, and owed a readback like any other. One
// that only points at the traffic asks nothing of the pilot.
func alertReadBack(category contract.TransmissionCategory, elements []contract.Element) bool {
	return category == contract.CategorySafetyAlert && len(elements) > 0
}

// readback checks whether the pilot has the instruction this position gave
// them. A correct readback is answered with silence.
//
// The shared readback package compares what went out with what came back. This
// role decides what to do about the answer: the correction, the reissue and the
// timer are its own.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	said, waiting := outstanding(state)
	if !waiting && !state.Identified {
		// A first call from an aircraft this position has never spoken to is a
		// check-in: there is nothing for it to be reading back. The model can
		// read "climbing five thousand" as a readback, and answering "say
		// again" would leave the aircraft unidentified, with no climb, vector
		// or handoff.
		return m.identify(ctx, rec, state, input, judged)
	}
	if !waiting {
		// The pilot is repeating something already read back, which asks
		// whether it was heard. "Say again" would invite another repeat, so it
		// is checked against what this position last said and answered.
		if last, said := lastSaid(state); said {
			return m.repeatedReadback(ctx, rec, state, stateVersion, input, last)
		}
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleDeparture,
		Instruction:  readback.Instruction{Text: said.text.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}

	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: said.id, ReadBack: true})
		return rec.Silent("departure_readback_correct", readbacks.Cancel(said.id))

	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{
			ID: said.id, Expected: said.expected, Heard: verdict.Heard,
		})
		return m.reissue(rec, state, said, input)

	default:
		// The console does not know. A model that failed, timed out or answered
		// below the confidence gate has not said the readback was wrong, so the
		// pilot is asked to repeat it and the instruction is not reissued. The
		// clock restarts, so no reminder follows on top of that question.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(said.id, input.Since()))
	}
}

// repeatedReadback answers a readback of an instruction already read back:
// "readback correct" where it is right; the instruction again, as a correction
// with a readback of its own, where it is wrong; and nothing where the check
// could not say, because "say again" would only prompt another repeat.
func (m *Module) repeatedReadback(ctx context.Context, rec *recorder, state State, stateVersion uint64,
	input contract.Input, last instruction) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleDeparture,
		Instruction:  readback.Instruction{Text: last.text.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		return rec.speak(input, contract.CategoryAdvisory, readbackCorrectWords(input.Flight.Callsign))
	case readback.Incorrect:
		rec.Add(eventReadbackRejected, readbackRejected{ID: last.id, Expected: last.expected, Heard: verdict.Heard})
		// Reopened as though it had never been read back, so reissue says it
		// again.
		reopened := state
		if climb := state.Climb; climb != nil && climb.ID == last.id {
			copied := *climb
			copied.ReadBack = false
			reopened.Climb = &copied
		}
		if vector := state.Vector; vector != nil && vector.ID == last.id {
			copied := *vector
			copied.ReadBack = false
			reopened.Vector = &copied
		}
		if speed := state.Speed; speed != nil && speed.ID == last.id {
			copied := *speed
			copied.ReadBack = false
			reopened.Speed = &copied
		}
		return m.reissue(rec, reopened, last, input)
	default:
		return rec.Silent("departure_repeated_readback_unverified")
	}
}

// lastSaid is the most recent instruction this position gave, read back or
// not: what a pilot repeating a readback is repeating.
func lastSaid(state State) (instruction, bool) {
	var latest instruction
	var issued time.Time
	found := false
	consider := func(at time.Time, said instruction) {
		if !found || !at.Before(issued) {
			latest, issued, found = said, at, true
		}
	}
	if climb := state.Climb; climb != nil {
		consider(climb.Issued, instruction{id: climb.ID, text: climb.Phrase, expected: fmt.Sprint(climb.AltitudeFt)})
	}
	if vector := state.Vector; vector != nil {
		consider(vector.Issued, instruction{id: vector.ID, text: vector.Phrase, expected: fmt.Sprint(vector.HeadingDeg), vector: true})
	}
	if speed := state.Speed; speed != nil {
		consider(speed.Issued, instruction{id: speed.ID, text: speed.Phrase, expected: fmt.Sprint(speed.Kts), speed: true})
	}
	return latest, found
}

// instruction is one thing Departure said that has not come back yet, reduced
// to what the readback check and the correction both need.
type instruction struct {
	id   string
	text contract.Phrase
	// heard is whether the cockpit has played it yet.
	heard bool
	// expected is this controller's own value for what the pilot got wrong, for
	// the rejection record. It is never taken from the model.
	expected string
	// vector and speed say which kind of instruction this is; neither set means
	// a climb.
	vector bool
	speed  bool
	// issued is when it was said, which bounds how long a missing delivery
	// result is waited for.
	issued time.Time
}

// outstanding is what Departure is waiting to hear back.
//
// A climb, a vector and a speed are separate instructions with separate timers
// and can all be outstanding. The most recent one wins, because a pilot reads
// back what they were just told.
func outstanding(state State) (instruction, bool) {
	var latest instruction
	var issued time.Time
	found := false
	if climb := state.Climb; climb != nil && !climb.ReadBack {
		latest = instruction{
			id: climb.ID, text: climb.Phrase, expected: fmt.Sprint(climb.AltitudeFt),
		}
		issued, found = climb.Issued, true
	}
	if vector := state.Vector; vector != nil && !vector.ReadBack {
		if !found || !vector.Issued.Before(issued) {
			latest = instruction{
				id: vector.ID, text: vector.Phrase,
				expected: fmt.Sprint(vector.HeadingDeg), vector: true,
			}
			issued, found = vector.Issued, true
		}
	}
	if speed := state.Speed; speed != nil && !speed.ReadBack {
		if !found || !speed.Issued.Before(issued) {
			latest = instruction{id: speed.ID, text: speed.Phrase, expected: fmt.Sprint(speed.Kts), speed: true}
			found = true
		}
	}
	return latest, found
}

// awaiting is the instruction a readback timer was set for, with how many
// reminders it has already had. It is matched by the timer's own ID, because
// each instruction sets its own timer.
func awaiting(state State, timerID string) (instruction, uint8, bool) {
	if climb := state.Climb; climb != nil && !climb.ReadBack &&
		readbacks.Arm(climb.ID, time.Time{}).ID == timerID {
		return instruction{
			id: climb.ID, text: climb.Phrase, heard: climb.Heard, expected: fmt.Sprint(climb.AltitudeFt),
			issued: climb.Issued,
		}, climb.Reminders, true
	}
	if vector := state.Vector; vector != nil && !vector.ReadBack &&
		readbacks.Arm(vector.ID, time.Time{}).ID == timerID {
		return instruction{
			id: vector.ID, text: vector.Phrase, heard: vector.Heard,
			expected: fmt.Sprint(vector.HeadingDeg), vector: true, issued: vector.Issued,
		}, vector.Reminders, true
	}
	if speed := state.Speed; speed != nil && !speed.ReadBack &&
		readbacks.Arm(speed.ID, time.Time{}).ID == timerID {
		return instruction{
			id: speed.ID, text: speed.Phrase, heard: speed.Heard, expected: fmt.Sprint(speed.Kts), speed: true,
			issued: speed.Issued,
		}, speed.Reminders, true
	}
	return instruction{}, 0, false
}

// reissue says the instruction again, as a new transmission with its own
// readback still to come.
//
// Every record that went out in the transmission being corrected moves to the
// new transmission's ID. A check-in's climb and vector share one transmission
// and one readback; moving only one would leave the other with its own clock
// and stale text to be checked against.
func (*Module) reissue(rec *recorder, state State, said instruction, input contract.Input) (contract.Outcome, error) {
	issued := input.TransmissionID()
	again := func(id string) bool { return id == said.id }
	// The climb first: re-keyed before the vector, it is never mistaken for a
	// climb whose vector has ended.
	if climb := state.Climb; climb != nil && !climb.ReadBack && again(climb.ID) {
		reissued := *climb
		reissued.ID = issued
		reissued.Issued = input.Since()
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventClimbIssued, climbIssued{Climb: reissued})
	}
	if speed := state.Speed; speed != nil && !speed.ReadBack && again(speed.ID) {
		reissued := *speed
		reissued.ID = issued
		reissued.Issued = input.Since()
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventSpeedIssued, speedIssued{Speed: reissued})
	}
	if vector := state.Vector; vector != nil && !vector.ReadBack && again(vector.ID) {
		reissued := *vector
		reissued.ID = issued
		reissued.Issued = input.Since()
		reissued.Heard, reissued.ReadBack, reissued.Reminders = false, false, 0
		rec.Add(eventVectorIssued, vectorIssued{Vector: reissued})
	}
	return rec.speak(input, contract.CategoryInstruction,
		correctionWords(input.Flight.Callsign, said.text.Words()),
		readbacks.Arm(issued, input.Since()))
}

// deliveryResultLostAfter is how long an instruction may go without the cockpit
// saying whether it played before the result is taken to be lost. The longest
// transmission plays in under half a minute, so a result still missing a minute
// after that is not coming, for example because the aircraft reconnected.
const deliveryResultLostAfter = 90 * time.Second

// resultLost reports an instruction whose delivery result has not come and is
// not coming. It is reminded about like any other, which says it again.
func resultLost(said instruction, now time.Time) bool {
	return !said.issued.IsZero() && now.Sub(said.issued) >= deliveryResultLostAfter
}
