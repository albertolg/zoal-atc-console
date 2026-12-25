package contract

// Transcript is one transmission of the pilot's, in words, and how they came
// to be sent.
type Transcript struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
	TurnID     string  `json:"turn_id"`
	// Ordinal is which of the aircraft's transmissions this is, on the same
	// count as FlightView.TurnsCaptured. A role records it to know what it has
	// worked through, and so whether anything is still in flight.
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
// to a model that reads them. It is the same for every seat.
//
// No prompt includes it today: none of the wordings tried did better against
// the corpora than the prompts without it (docs/design.md, "Telling the model
// the words are a transcript"). Measure any new wording before putting it in a
// prompt.
//
// The words of a spoken turn are a speech-to-text transcript, which misspells
// what it hears: "C21" for AC21, "Montreux Center" for Montreal Center. Reading
// a misspelt word as the word it plainly is, is the only correction the note
// allows. It must not suggest that words may have been dropped, because the
// model then accepts a readback that leaves out a hold short.
//
// Fixes and procedures are left out of what may be corrected. Whether "DENDS4"
// is the DEANS4 arrival or a different one is the readback check's own rule,
// and a general licence makes the model accept a different procedure as the
// expected one.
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
