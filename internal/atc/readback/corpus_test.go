package readback_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// What controllers say, what pilots say back, and which of those is a readback.
//
// This corpus exists because the comparison moved. It used to live in seven
// controller packages as string handling — a table of spoken digits here, a
// four-digit run matcher there, a callsign reducer, a route parser — and each
// of those had a deterministic test next to it. One prompt answers for all
// seven now, so those tests would be asserting a stub's opinion. The rules they
// protected are real and were each paid for by a live finding, so they are
// written down here instead and put to the model that will actually decide
// them.
//
// Like the controller corpora, this file is in the ordinary build so the cases
// are checked for shape on every `make gate`, and the run against a real model
// is behind the `model` tag in acceptance_test.go.

// CorpusVersion changes when the cases do, so a recorded run says which corpus
// it passed.
const CorpusVersion = "readback-corpus-8"

// exchange is one instruction, one reply, and whether that reply is a readback
// of it.
type exchange struct {
	Name string
	// Said is what the controller transmitted.
	Said string
	// Heard is what the pilot said back, worded the way somebody would word it.
	// Several are damaged the way this console's own transcriber damages them.
	Heard string
	// Must is what the role told the check it requires back, where that is a
	// facility rule rather than a reading of the words.
	Must []string
	// Want is the verdict the check has to reach.
	Want readback.Result
	// Element is what a wrong or missing readback has to name. Empty means the
	// case does not assert which element, only that it was refused.
	Element string
	// Missing distinguishes a value said wrongly from one never said. The two
	// have different answers on the radio and controllers branch on it.
	Missing bool
	// Why is the finding or the rule this case exists for.
	Why string
}

// corpus is every readback rule this console depends on.
var corpus = []exchange{
	// DAL114 at CYYZ on 7 October. Each was refused, and each had said the
	// value: the words after it were the callsign, or the fix the vectors went
	// to as the transcriber spelled it.
	{
		Name: "a callsign after the hold short",
		Said: "DAL114, taxi to runway two three via Alpha Lima, Alpha, Romeo, Bravo, Juliett, follow the A339, hold short of runway two three.",
		Heard: "Text you to runway 23V Alpha Lima Alpha Romeo Bravo Juliet. We'll follow the A339. " +
			"Hold short runway 23 Delta Alpha Lima 114.",
		Must: []string{"hold_short"},
		Want: readback.Correct,
		Why:  "refused as expected 23, heard \"23 Delta Alpha Lima\": the callsign is not part of the hold short",
	},
	{
		Name:  "the heading and the fix the vectors go to",
		Said:  "DAL114, radar contact, three miles southwest of Toronto Lester B Pearson Intl, climb and maintain one two thousand, fly heading two four five, vectors to TILAM.",
		Heard: "If I'm going to maintain 12000 245 for Thailand, Delta Alpha Lima 114.",
		Want:  readback.Correct,
		Why:   "refused as expected 245, heard \"245 for Thailand\": TILAM through the transcriber is not part of the heading",
	},
	{
		Name:  "the same readback, worse transcribed",
		Said:  "DAL114, radar contact, three miles southwest of Toronto Lester B Pearson Intl, climb and maintain one two thousand, fly heading two four five, vectors to TILAM.",
		Heard: "Climate maintain 1, 2000 by heading 245 vectors to Thailand delta Alpha Lima 114.",
		Want:  readback.Correct,
		Why:   "answered say again: climb, twelve thousand, heading 245 and the vectors are all there",
	},
	{
		Name:  "verbatim",
		Said:  "TEST123, runway 25, cleared for takeoff.",
		Heard: "runway two five cleared for takeoff, TEST123",
		Want:  readback.Correct,
		Why:   "the ordinary case, said back the ordinary way",
	},
	{
		// A follow is a description of traffic, not a value the aircraft is
		// cleared to. Ground issues it inside the taxi instruction (FAA
		// 3-7-1), and a pilot who reads back the route and the hold short and
		// leaves it out has read the instruction back.
		Name:  "a follow left out of an otherwise complete readback",
		Said:  "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, follow the A320, hold short of runway 14.",
		Heard: "runway two five via charlie alpha bravo, hold short of one four, TEST123",
		Must:  []string{"hold_short"},
		Want:  readback.Correct,
		Why: "the follow is what to look for out of the window; the route and " +
			"the hold short are what the aircraft is cleared to do",
	},
	{
		// And the follow must not absorb the hold short. An instruction that
		// carries both and comes back with only the traffic is a pilot who has
		// not read back the thing that keeps them off a runway.
		Name:  "a follow read back without the hold short",
		Said:  "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, follow the A320, hold short of runway 14.",
		Heard: "following the A320, runway two five via charlie alpha bravo, TEST123",
		Must:  []string{"hold_short"},
		Want:  readback.Incorrect, Element: "hold_short", Missing: true,
		Why: "FAA 3-7-2: a follow confers no runway authority and does not replace the hold short",
	},
	{
		Name:  "abbreviated but complete",
		Said:  "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14.",
		Heard: "charlie alpha bravo, hold short one four, test one two three",
		Want:  readback.Correct,
		Why: "a pilot who abbreviates has still read it back; requiring every " +
			"word failed readbacks that were correct",
	},
	{
		Name:  "spoken digits are the same value as numerals",
		Said:  "TEST123, squawk 4776.",
		Heard: "squawk four seven seven six, test one two three",
		Want:  readback.Correct,
		Why: "the transcriber writes down whichever it heard, and two consoles " +
			"disagreed about the same words at temperature zero",
	},
	{
		Name:  "aviation pronunciations",
		Said:  "TEST123, climb and maintain flight level 390.",
		Heard: "flight level tree niner zero, test wun two tree",
		Want:  readback.Correct,
		Why:   "niner, tree and fife are digits, and pilots say them",
	},
	{
		Name:  "the whole pavement names the runway",
		Said:  "TEST123, runway 25, cleared for takeoff.",
		Heard: "cleared for takeoff zero seven two five, TEST123",
		Want:  readback.Correct,
		Why: "07/25 is one runway and a pilot naming both ends has named the " +
			"one they were cleared onto; comparing wording alone reissued a " +
			"clearance the pilot already had, on a frequency where that costs " +
			"a departure",
	},
	{
		Name:    "the reciprocal alone is a different runway",
		Said:    "TEST123, runway 25, cleared for takeoff.",
		Heard:   "cleared for takeoff runway zero seven, TEST123",
		Want:    readback.Incorrect,
		Element: "runway",
		Why:     "naming the other end is not a readback of this one",
	},
	{
		Name:  "courtesy words are not errors",
		Said:  "TEST123, contact Ottawa Ground 121.9.",
		Heard: "one twenty one point niner, good day, TEST123",
		Want:  readback.Correct,
		Why:   "extra words the controller did not say never make a readback wrong",
	},
	{
		Name:    "one digit wrong in the code",
		Said:    "TEST123, cleared to CYYZ as filed, climb and maintain 5000, squawk 4776.",
		Heard:   "cleared to CYYZ as filed, five thousand, squawk four seven seven five, TEST123",
		Want:    readback.Incorrect,
		Element: "squawk",
		Why: "a clearance issued to a code nobody is squawking belongs to no " +
			"aircraft on any radar",
	},
	{
		Name:    "a level that lost a digit",
		Said:    "TEST123, cleared to CYYZ as filed, climb and maintain flight level 290, squawk 4776.",
		Heard:   "cleared to CYYZ, flight level 2900, squawk four seven seven six, TEST123",
		Want:    readback.Incorrect,
		Element: "altitude",
		Why: "whisper rendered 'flight level two niner zero' as 'flight level " +
			"2900'; this console cannot tell that from a pilot who said two " +
			"thousand nine hundred, and 2-4-3 wants the item to be correct",
	},
	{
		Name:  "the whole route, with a taxiway name the transcriber bent",
		Said:  "ACA122, taxi to runway 33 right via Echo Yankee, Echo, Victor, hold short of runway 33 right.",
		Heard: "Taxi to runway 33R via Echo Yankee, Echo, Vector, hold short of runway 33R, Air Canada 122.",
		Must:  []string{"taxi_route", "hold_short"},
		Want:  readback.Correct,
		Why:   "the same flight's earlier readback: every taxiway, one of them as the transcriber heard it",
	},
	{
		Name:    "the hold short alone, when the route is required",
		Said:    "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14.",
		Heard:   "hold short runway one four, test one two three",
		Must:    []string{"taxi_route", "hold_short"},
		Want:    readback.Incorrect,
		Element: "taxi_route",
		Missing: true,
		Why:     "Ground requires the route back, so leaving it out is not a readback",
	},
	{
		Name:    "the hold short is dropped",
		Said:    "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14.",
		Heard:   "runway two five via charlie alpha bravo, test one two three",
		Must:    []string{"hold_short"},
		Want:    readback.Incorrect,
		Element: "hold_short",
		Missing: true,
		Why:     "the hold short is what keeps an aircraft off a runway",
	},
	{
		Name:    "the wrong hold short",
		Said:    "TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14.",
		Heard:   "runway two five, charlie alpha bravo, hold short zero seven, test one two three",
		Must:    []string{"hold_short"},
		Want:    readback.Incorrect,
		Element: "hold_short",
		Why:     "stopping short of the wrong runway is not complying",
	},
	{
		Name:    "a climb left out of the readback",
		Said:    "Air Canada forty-two, radar contact, one mile southwest of Ottawa, climb and maintain one three thousand, fly heading zero five five, vectors to TAKOL.",
		Heard:   "FLY HEADING 055 VICTORS TO TACO, AIR CANADA 42.",
		Want:    readback.Incorrect,
		Element: "altitude",
		Missing: true,
		Why: "out of Ottawa on 20 November this was called correct: a level is " +
			"always read back (Doc 4444 4.5.7.5.1)",
	},
	{
		Name:    "a code hiding inside a frequency is not a readback of it",
		Said:    "TEST123, cleared to CYYZ as filed, departure frequency 128.4776, squawk 4776.",
		Heard:   "cleared to CYYZ as filed, departure frequency one two eight point four seven seven six, test one two three",
		Must:    []string{"squawk"},
		Want:    readback.Incorrect,
		Element: "squawk",
		Missing: true,
		Why: "a readback is not a search for digits that happen to be present, " +
			"and the code is in there without ever having been said as one",
	},
	{
		Name:    "nothing that resembles a readback",
		Said:    "TEST123, climb and maintain 8000.",
		Heard:   "TEST123, we're looking for higher shortly",
		Must:    []string{"altitude"},
		Want:    readback.Incorrect,
		Element: "altitude",
		Missing: true,
		Why:     "an item never read back is not one that was read back correctly",
	},
	{
		Name:  "information passed along need not come back",
		Said:  "TEST123, runway 25, wind 250 at 8, cleared for takeoff.",
		Heard: "cleared for takeoff two five, TEST123",
		Want:  readback.Correct,
		Why: "the wind is a fact the controller passed on, not a value the " +
			"clearance authorises; failing this told pilots who had done " +
			"nothing wrong that they had",
	},
	{
		Name:  "the clearance limit is not required back",
		Said:  "TEST123, cleared to CYYZ as filed, climb and maintain 5000, squawk 4776.",
		Heard: "as filed, five thousand, squawk four seven seven six, TEST123",
		Must:  []string{"squawk"},
		Want:  readback.Correct,
		Why: "neither order makes a readback incomplete for leaving out the " +
			"airport it is going to (7110.65BB 2-4-3, TC AIM RAC 6.1)",
	},
	{
		// Live out of Ottawa, word for word as the transcriber wrote it. The
		// model read "1/2000" as fifteen hundred and answered "negative,
		// climb and maintain one two thousand" to a pilot who had said it.
		Name: "the thousands written with a slash, in a whole clearance read back",
		Said: "AC21, cleared to Vancouver Intl airport, CYOW four departure as filed, climb and maintain one " +
			"two thousand, expect flight level three eight zero, one zero minutes after departure, departure " +
			"frequency one two eight point one seven five, squawk one zero seven zero, altimeter three zero " +
			"zero eight, advise you have information Alpha.",
		Heard: "- Clear to Vancouver International Airport, Charlie Yankie Oscar Whiskey for departure as " +
			"filed. Climb and maintain 1/2000. Expect flight level 3-8-0 10 minutes after departure. Departure " +
			"frequency 128.175. Squawk 1-0-7-0. I have information alpha AC21.",
		Must: []string{"squawk"},
		Want: readback.Correct,
		Why: "the transcriber writes the thousands spelled digit by digit with a slash or a dash between " +
			"them; \"1/2000\" is one two thousand, never a fraction",
	},
	{
		// The same spelling, said back as a correction on its own.
		Name:  "a correction's thousands written with a dash",
		Said:  "AC21, negative, climb and maintain one two thousand.",
		Heard: "climb and maintain 1-2,000 AC21",
		Want:  readback.Correct,
		Why:   "\"1-2,000\" is one two thousand said digit by digit",
	},
	{
		Name:  "phonetic letters are letters",
		Said:  "TEST123, taxi to the ramp via Bravo, Alpha.",
		Heard: "via B A to the ramp, test one two three",
		Want:  readback.Correct,
		Why:   "however the transcriber wrote the taxiway down, it is one taxiway",
	},
	// ACA21 into Ottawa on 26 October: "descend via the DEANS four arrival" read
	// back three times through whisper and refused each time.
	{
		Name:  "a procedure name bent by the recogniser is the name",
		Said:  "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five.",
		Heard: "Descend via the DENDS4 arrival, expect runway 25, Air Canada 21.",
		Want:  readback.Correct,
		Why:   "refused as expected DEANS, heard DENDS: the same arrival through the transcriber",
	},
	{
		Name:  "a procedure name spelled in phonetics is the name",
		Said:  "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five.",
		Heard: "Descent via the Delta Echo Alpha November, SYRIA4 arrival. Expect runway 25, Air Canada 21.",
		Want:  readback.Correct,
		Why:   "refused as expected DEANS, heard SYRIA4: the pilot spelled DEANS and whisper ran \"Sierra four\" together",
	},
	{
		Name:  "a procedure read back in the controller's words",
		Said:  "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five.",
		Heard: "Descend via the DEANS four arrival, expect runway two five, Air Canada 21.",
		Want:  readback.Correct,
		Why:   "the one of the four that was accepted",
	},
	{
		Name:    "a different procedure is a wrong readback",
		Said:    "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five.",
		Heard:   "Descend via the MERIT four arrival, expect runway 25, Air Canada 21.",
		Want:    readback.Incorrect,
		Element: "procedure",
		Why:     "a name the recogniser bends is still the name; another name is another arrival",
	},
}

// The corpus is a gate on its own shape: a case that says nothing about what it
// wants, or names an element on a verdict that has no element, is a case that
// would pass for the wrong reason when the model run is finally made.
func TestCorpusIsWellFormed(t *testing.T) {
	require.NotEmpty(t, corpus)
	seen := map[string]bool{}
	for _, this := range corpus {
		t.Run(this.Name, func(t *testing.T) {
			assert.NotEmpty(t, strings.TrimSpace(this.Said), "an exchange needs an instruction")
			assert.NotEmpty(t, strings.TrimSpace(this.Heard), "an exchange needs a reply")
			assert.NotEmpty(t, strings.TrimSpace(this.Why), "every case records why it exists")
			assert.False(t, seen[this.Name], "case names are how a failure is found")
			seen[this.Name] = true

			switch this.Want {
			case readback.Correct:
				assert.Empty(t, this.Element, "a correct readback names no element")
				assert.False(t, this.Missing, "a correct readback is missing nothing")
			case readback.Incorrect:
				assert.NotEmpty(t, this.Element,
					"a refused readback names what was wrong, or the role cannot answer it")
			default:
				t.Fatalf("a case may want correct or incorrect, not %q", this.Want)
			}
		})
	}
}

// Both halves of the corpus are represented. A corpus that had drifted to all
// acceptances would pass while proving the check refuses nothing.
func TestCorpusRefusesAndAcceptsBoth(t *testing.T) {
	var accepts, refuses, missing int
	for _, this := range corpus {
		switch {
		case this.Want == readback.Correct:
			accepts++
		case this.Missing:
			refuses++
			missing++
		default:
			refuses++
		}
	}
	assert.GreaterOrEqual(t, accepts, 5, "a check that accepts nothing is a broken frequency")
	assert.GreaterOrEqual(t, refuses, 5, "a check that refuses nothing is not a check")
	assert.GreaterOrEqual(t, missing, 2,
		"said wrongly and never said have different answers, so both are exercised")
}
