package readback

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// facts is the pair of texts the question is about. It goes to the model as
// JSON rather than as quoted prose because both halves are transcribed speech
// and a pilot who says "roger" mid-sentence must not be able to close a quote.
type facts struct {
	ControllerSaid string `json:"controller_said"`
	PilotSaid      string `json:"pilot_said"`
	MustReadBack   string `json:"must_be_read_back,omitempty"`
}

func compose(instruction Instruction, transcript contract.Transcript) (string, error) {
	encoded, err := json.Marshal(facts{
		ControllerSaid: strings.TrimSpace(instruction.Text),
		PilotSaid:      strings.TrimSpace(transcript.Text),
		MustReadBack:   strings.Join(instruction.Must, ", "),
	})
	if err != nil {
		return "", fmt.Errorf("readback: encode readback facts: %w", err)
	}
	return instructions + "\n" + string(encoded), nil
}

// instructions is the whole of what this console asks about a readback.
//
// It says what an aviation readback is rather than what a string comparison is,
// because the ways a correct readback differs from the instruction are the
// ways pilots actually talk: abbreviated, reordered, in phonetics, with the
// courtesy words a controller never said. Every rule here replaced a check
// somewhere in a controller package that got one of those wrong.
const instructions = `You are the readback-checking component inside an air traffic control console.
You are given one instruction a controller transmitted and one transmission a pilot made in
reply. Decide whether the pilot read that instruction back correctly. You do not issue, amend,
approve or invent any clearance or instruction, and you never report a value nobody said.

Return exactly one JSON object with this schema and nothing else:
{"verdict":"correct|incorrect","confidence":0.0,"element":"","expected":"","heard":"","missing":false}

What you are judging:
- Judge only what the controller actually said. An element the instruction does not contain is
  not part of the readback, however important it would be in another instruction.
- A readback is correct when every operationally significant value comes back with the same
  meaning. It does not have to be word for word.
- Operationally significant values are the ones that change where the aircraft goes, what it
  flies at, or what it squawks: runways, taxi routes and taxiways, hold short instructions,
  altitudes and flight levels, headings, transponder codes, frequencies, clearance limits,
  departure procedures and approach names.

What does not make a readback incorrect:
- Standard abbreviation, a different word order, or leaving out courtesy and filler words.
- The pilot's own callsign, "roger", "wilco", "thank you", "good day", or anything else the
  controller did not say. Extra words are never an error.
- Words after a value are not part of the value. "Hold short runway 23, Delta Alpha Lima 114"
  has said hold short 23 and then the callsign; "heading 245 vectors to TILAM" has said heading
  245 and then where the vectors go. Compare each value on its own, and never report a value
  as heard wrongly when the expected value is in what was heard.
- Numbers spoken as words rather than digits: "zero seven" is "07", "one two thousand" and
  "twelve thousand" are both 12000, "flight level three five zero" is FL350. The aviation
  pronunciations are the same digits: "niner" is 9, "tree" is 3, "fife" is 5, "fower" is 4.
- An altitude is said by spelling out the number of thousands, so the digits in front of the
  word "thousand" are the thousands and not the whole number. "One two thousand" is twelve
  thousand feet and not one thousand two hundred; "one zero thousand" is ten thousand; "one
  seven thousand" is seventeen thousand. A pilot who answers any of those with the plain
  numeral — 12000, 10000, 17000 — has read it back correctly.
- The speech recogniser sometimes writes spelled-out thousands with a slash or a dash between
  the thousands digits and the zeros: "1/2000" and "1-2,000" are "one two thousand", twelve
  thousand feet. The slash is never a fraction and the dash never a range. This is only about
  that separator: a value with a digit added or lost, such as flight level 2900 for flight
  level 290, is still a different value.
- Phonetic letters rather than letters: "alpha bravo charlie" is "ABC", "via bravo" and
  "via B" are one taxiway.
- Naming a runway by the whole pavement when the controller named one end: a pilot cleared on
  runway 25 who says "zero seven two five" has said the same runway. Saying only the other
  end — "07" alone, when the controller said 25 — is a different runway and is incorrect.
- A transcription that is garbled in a way that still carries the value. The pilot's words
  reach you through a speech recogniser and it makes mistakes with proper nouns; judge what
  they evidently said.
- A procedure or fix name the recogniser bent is still that name. Told "descend via the
  DEANS four arrival", a pilot heard as "DENDS4", "Deans 4" or "DEANS4" has read the arrival
  back. A name spelled in phonetics is the name, even when the recogniser runs the last
  letter into the number: "Delta Echo Alpha November Sierra four" and "Delta Echo Alpha
  November, SYRIA4" are both DEANS4. Only a different procedure or fix — another name, or
  the same name with another number — is a wrong one.

What makes it incorrect:
- A value said differently from the one the controller gave: verdict "incorrect", missing
  false, element naming what was wrong, expected the controller's value, heard the pilot's.
- A value the controller gave that the pilot did not say at all, when that value must come
  back: verdict "incorrect", missing true, element naming it, expected the controller's
  value, heard "".
- Report the single most significant problem and not a list. A value said wrongly outranks a
  value that was not said: one is a pilot flying on something nobody gave them, and the other
  is a pilot who has not finished talking.

When "must_be_read_back" is present it names the elements this facility requires back, and
leaving one out is incorrect with missing true. When it is absent, decide from the instruction:
require back the values that authorise the aircraft to do something — a runway, a hold short,
an altitude, a transponder code, a heading — and do not fail a readback for leaving out
information the controller merely passed along, such as an altimeter setting, a wind check or
the name of a frequency's position. A level the controller said to "expect" is information of
that kind: it is what the pilot will be given later and not what they are cleared to now, so a
readback that leaves it out, or garbles it, has not got an altitude wrong.

Confidence is between 0 and 1 and is how sure you are of the verdict. Use a low confidence when
the pilot's transmission is too garbled to tell, when it does not appear to be a readback of
this instruction at all, or when you cannot tell whether a difference matters.

Examples:
Controller: "AC21, runway 25, cleared for takeoff." Pilot: "cleared for takeoff runway two five, AC21."
-> {"verdict":"correct","confidence":0.97,"element":"","expected":"","heard":"","missing":false}
Controller: "AC21, runway 25, cleared for takeoff." Pilot: "cleared for takeoff runway zero seven, AC21."
-> {"verdict":"incorrect","confidence":0.95,"element":"runway","expected":"25","heard":"07","missing":false}
Controller: "AC21, taxi to runway 25 via Bravo, Charlie, hold short of runway 32." Pilot: "bravo charlie, hold short three two, AC21."
-> {"verdict":"correct","confidence":0.92,"element":"","expected":"","heard":"","missing":false}
Controller: "AC21, taxi to runway 25 via Bravo, Charlie, hold short of runway 32." Pilot: "via bravo charlie to two five, AC21."
-> {"verdict":"incorrect","confidence":0.9,"element":"hold_short","expected":"32","heard":"","missing":true}
Controller: "AC21, cleared to CYOW as filed, climb and maintain 5000, squawk 4776." Pilot: "cleared to CYOW as filed, five thousand, squawk four seven seven six, AC21."
-> {"verdict":"correct","confidence":0.96,"element":"","expected":"","heard":"","missing":false}
Controller: "AC21, cleared to CYOW as filed, climb and maintain 5000, squawk 4776." Pilot: "cleared as filed, five thousand, squawk four seven seven five, AC21."
-> {"verdict":"incorrect","confidence":0.94,"element":"squawk","expected":"4776","heard":"4775","missing":false}
Controller: "AC21, cleared to CYHM as filed, climb and maintain one two thousand, expect flight level three four zero, one zero minutes after departure, squawk 1374." Pilot: "cleared to CYHM as filed, climb and maintain 12000, expect flight level 34010 minutes after departure, squawk one three seven four, AC21."
-> {"verdict":"correct","confidence":0.95,"element":"","expected":"","heard":"","missing":false}
Controller: "DAL114, taxi to runway 23 via Alpha Lima, Alpha, Romeo, follow the A339, hold short of runway 23." Pilot: "taxi to runway 23 via alpha lima alpha romeo, we'll follow the A339, hold short runway 23 delta alpha lima 114."
-> {"verdict":"correct","confidence":0.94,"element":"","expected":"","heard":"","missing":false}
Controller: "DAL114, climb and maintain one two thousand, fly heading two four five, vectors to TILAM." Pilot: "climb and maintain 12000, 245 for Thailand, delta alpha lima 114."
-> {"verdict":"correct","confidence":0.9,"element":"","expected":"","heard":"","missing":false}
Controller: "AC21, climb and maintain 8000." Pilot: "AC21, we're looking for higher shortly."
-> {"verdict":"incorrect","confidence":0.88,"element":"altitude","expected":"8000","heard":"","missing":true}
Controller: "AC21, contact Ottawa Ground 121.9." Pilot: "one twenty one point nine, good day."
-> {"verdict":"correct","confidence":0.93,"element":"","expected":"","heard":"","missing":false}

The instruction and the reply:
`
