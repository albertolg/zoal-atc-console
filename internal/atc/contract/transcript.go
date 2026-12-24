package contract

// Transcript is one transmission of the pilot's, in words, and how they came
// to be sent.
type Transcript struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
	TurnID     string  `json:"turn_id"`
	// Ordinal is which of the aircraft's transmissions this is, on the same
	// count as FlightView.TurnsCaptured. A role records it to know what it has
	// worked through, which is the other half of answering whether anything is
	// still in flight.
	Ordinal uint64 `json:"ordinal,omitempty"`
	// Typed is a turn the pilot typed in the panel rather than spoke. Empty
	// is spoken: the cockpit's speech recogniser wrote the words.
	Typed bool `json:"typed,omitempty"`
	// Datalink is a turn sent by datalink (MenuItem.Datalink): not on the
	// air, and answered the same way.
	Datalink bool `json:"datalink,omitempty"`
	// Selection is the menu item the pilot pressed to make this call. The
	// text is then that item's sentence, word for word. Absent for every
	// spoken or typed turn.
	Selection *Selection `json:"selection,omitempty"`
}

// Provenance is how the pilot's words reached the console, written to be said
// to a model that reads them. It is a fact about the input, the same for every
// seat, and decides nothing.
//
// No prompt says it today. Put above the words in every role judge, the
// readback check and the answer desk, three wordings of it were measured
// against the corpora on the production model, and none did better than the
// prompts without it: the 16 cases that failed with the first wording passed 9
// of 16 without any note and 6 of 16 with the last one, each wording fixing
// some cases and breaking others ("docs/design.md", "Telling the model the
// words are a transcript"). It stays so the next attempt starts from what was
// learned, and is measured before it goes back into a prompt.
//
// The words of a spoken turn are a speech-to-text transcript (whisper, run in
// the cockpit). It misspells what it hears: "C21" for AC21, "Montreux Center"
// for Montreal Center, "HA BBS7" for HABBS7. A model told so reads a word that
// is there as the word it plainly is.
//
// That is the only correction it is allowed. The first version also told it to
// read through "words dropped", and the model took that as licence: a taxi
// readback that left out the hold short was judged correct, a different
// procedure name was judged the same one, and a conversation about lunch was
// judged a call. A missing hold short is the most dangerous thing a readback
// can lack, and "the recogniser dropped it" is never the answer a controller
// may assume. So this says, as plainly as it says anything, that what is
// missing is missing and what differs is different.
//
// Fixes and procedures are left out of what it may correct. Whether "DENDS4"
// is the DEANS4 arrival or a different one is the readback check's own rule,
// with its own edit-distance test (names.go), and a general licence to read a
// bent procedure name as the one expected made the model call a different
// procedure the same.
func (t *Transcript) Provenance() string {
	if t.Typed {
		return `About the pilot's words: the pilot typed them in a text box rather than speaking.
Expect typing errors and shorthand, such as "rwy" for runway or a missing space. Read a
word that is there as the word it plainly is. Never add what is not there.`
	}
	return `About the pilot's words: they are a speech-to-text transcript of a radio
transmission, written by a speech recogniser (whisper), not typed. The recogniser misspells
words it hears: "tree" for three, "fife" for five, "niner" for nine, "C21" for AC21,
"Montreux Center" for Montreal Center, "iOS" for ILS, and numbers written as digits or as
words. Where a word that is there is plainly a misspelling of standard phraseology, a
callsign or a station, read it as that word.

That is the only correction to make, and it never changes what kind of transmission this
is: what reads as a readback of the last instruction is still a readback once a word in it
is spelled right. Never add what the transcript does not say: an
instruction, a value or a word that is missing is missing, not misheard. A number, runway,
code, heading, altitude, procedure or name that differs from what you expected is what the
pilot said, not a recognition error. Words that are not an ATC transmission, such as
conversation, background noise or nonsense, stay that, and are never read as phraseology.
When you are unsure, lower your confidence instead of correcting.`
}
