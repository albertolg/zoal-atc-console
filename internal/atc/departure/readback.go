package departure

import (
	"context"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// requiresReadback is the category rule Departure applies to every transmission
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

// readback is where Departure finds out whether the pilot has the altitude it gave
// them. A correct readback is answered with silence, which is what a radar
// frequency sounds like.
//
// What is compared is the transmission that went out against the transmission
// that came back, and that comparison is the shared readback package's. This
// role decides only what to do about the answer: Departure owns the correction,
// the reissue and the timer, and owns them the same way whether the readback
// was one element or twenty.
func (m *Module) readback(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	said, waiting := outstanding(state)
	if !waiting && !state.Identified {
		// A first call from an aircraft this position has never spoken to is a
		// check-in, whatever words the pilot used and whatever the model made
		// of them. There is nothing outstanding for them to be repeating,
		// because this controller has not said anything to them yet.
		//
		// The model reads a check-in that mentions a level as a readback of one
		// — "departure, AC21, climbing five thousand via three thousand" — and
		// that is a fair reading of the words in isolation. It is not a fair
		// reading of the situation, and the situation is a fact this package
		// holds rather than one the model has to get right. Answering "say
		// again" to a pilot's opening call leaves them unidentified, and an
		// unidentified aircraft gets no climb, no vector and no handoff: one
		// misread word ends the whole flight's service.
		return m.identify(ctx, rec, state, input, judged)
	}
	if !waiting {
		// Identified, and nothing outstanding to read back: the pilot is
		// repeating something already read back. Out of Ottawa on 20 November
		// AC42 read back the heading of "climb and maintain one three thousand,
		// fly heading zero five five", heard the silence a correct readback
		// gets, and read the whole of it back twice more; each was answered
		// "say again", which is an invitation to read it back again, and the
		// frequency went round that loop until the pilot gave up. A pilot
		// repeating a readback is asking whether it was heard, so it is checked
		// against what this position last said and answered.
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
		// below the confidence gate has not said the readback was wrong, and
		// treating it as wrong reissues an instruction the pilot already has
		// every time the provider is slow. Asking is the safe answer, and the
		// readback timer is still running, so this stays bounded.
		// The clock starts again: the pilot has just been asked to say it
		// again, and reminding them on top of that answer is talking over
		// them.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign),
			readbacks.Arm(said.id, input.Since()))
	}
}

// repeatedReadback answers a readback of an instruction already read back:
// "readback correct" where it is right, so the pilot knows it was heard; the
// instruction again, as a correction with a readback of its own, where it is
// wrong; and nothing where the check could not say, because "say again" is
// what started the loop and asking for the readback a third time is no answer.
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
		// Said again as though it had never been read back, which is what a
		// wrong readback of it means.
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
	// the rejection record. Never the model's: the model reads the difference,
	// and what was actually assigned is a fact this package holds.
	expected string
	// vector and speed distinguish the three, because reissuing one is not
	// reissuing another.
	vector bool
	speed  bool
	// issued is when it was said, which bounds how long a missing delivery
	// result is waited for.
	issued time.Time
}

// outstanding is what Departure is waiting to hear back.
//
// There can be two. A climb and a vector are separate instructions with
// separate timers, and a pilot can be sitting on both — and this used to look
// only at the climb, so a pilot reading a heading back correctly was told to
// say again, every time, for as long as they were being vectored. The heading
// had been issued, the readback was right, and the console had no way to hear
// it.
//
// The most recent one wins where both are outstanding. A pilot reads back what
// they were just told, and when this position has said two things the second is
// the one still in the air.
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
// reminders it has already had.
//
// By the timer's own ID rather than by whichever instruction the state happens
// to hold, because a climb and a vector each set one and the wrong answer here
// reminds a pilot about the wrong instruction.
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
// Everything that went out in the transmission being corrected is said again,
// under the new transmission's ID. The check-in's climb and vector are one
// transmission with one readback, and reissuing only the one the readback was
// checked against split them: out of CYUL the pilot heard "heading 280" as
// "FL280", the correction re-keyed the heading alone, and the climb kept the
// old ID with a clock of its own. Its reminder went out on top of the
// correction, the two reminded together a half-minute later, the pilot's
// correct readback then confirmed only the heading, and once the vector had
// ended in a direct the pilot's readback of the direct was checked against
// the climb's stale text and answered "negative… fly heading two eight zero".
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

// deliveryResultLostAfter is how long an instruction may go without the
// cockpit saying whether it played before the answer is taken to be lost.
//
// The longest transmission plays in well under half a minute, and a result
// that has not come in a minute after that never will. Out of Toronto the
// aircraft reconnected three seconds after a correction was queued; neither it
// nor the next transmission was ever acknowledged, and this position answered
// "not yet heard" every twenty seconds for the rest of the climb: no reminder,
// no readback, and a vector to TETAD that was never ended.
const deliveryResultLostAfter = 90 * time.Second

// resultLost reports an instruction whose delivery result has not come and is
// not coming. It is reminded about like any other, which says it again.
func resultLost(said instruction, now time.Time) bool {
	return !said.issued.IsZero() && now.Sub(said.issued) >= deliveryResultLostAfter
}
