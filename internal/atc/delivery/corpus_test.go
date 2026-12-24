package delivery_test

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// What pilots actually say, and what this controller has to make of it.
//
// The rest of the suite proves the policy after an intent has been chosen: it
// hands Delivery a prewritten judgement and checks what it does with one. That
// is worth having and it is not acceptance evidence, because a stub returning
// `clearance_detail` says nothing about whether the production prompt and the
// configured model can choose `clearance_detail` from "charlie yankee uniform
// lima". A whole intent can look implemented while the real model calls every
// instance of it unknown.
//
// So the corpus lives here, in the ordinary build, and the run against a real
// model lives behind the `model` tag next to it. Keeping the two apart is what
// lets this file be a gate: the utterances are checked against the use cases on
// every `make gate`, so a use case that grows a spoken path and no words to
// prove it with fails immediately rather than at whatever point somebody next
// remembers to run the model.

// CorpusVersion changes when the utterances do, so a recorded acceptance run
// says which corpus it passed. Bump it when adding, removing or rewording a
// case; leave it alone for a comment.
const CorpusVersion = "delivery-corpus-16"

// utterance is one thing a pilot says and what must become of it.
//
// Want is the intent the production judge has to reach. Effect is what the
// controller must then do about it, asserted through the transmission or the
// committed state rather than through anything the model returned: a confidence
// decimal that drifts by a hundredth is not a regression, and a clearance to
// the wrong airport is.
type utterance struct {
	Name string
	// Says is the transmission, worded the way somebody would word it. Several
	// entries are damaged the way this console's own transcriber damaged them.
	Says string
	// Want is the intent recorded in Delivery's private state.
	Want string
	// UseCases are the use cases these words exercise.
	UseCases []string
	// Opening is a transmission that has to come first for this one to mean
	// anything — the clearance a readback is a readback of.
	// Opening must not name a callsign the console does not hold: the identity
	// fence would refuse it, and the turn under test would be answered against
	// a clearance that was never issued.
	Opening string
	// Also is what else this transmission said, when it said more than one
	// thing. Named in the order a controller deals with them, which is not
	// necessarily the order the pilot spoke them.
	Also []string
	// Silent marks a transmission a controller answers with nothing. Saying
	// something back to "roger" starts another exchange, and on a shared
	// frequency that is a transmission somebody else was waiting to make.
	Silent bool
	// Answer is a phrase the controller's reply must contain.
	//
	// It exists for the cases where the intent alone proves nothing. A
	// transmission naming a callsign the console does not hold is classified
	// the same whether or not the model extracted the name — the difference
	// shows up only in what the controller then says, and a slot that is never
	// extracted is a fence that never fires.
	Answer string
}

// The corpus. Ordinary wording, abbreviated wording, and the wording this
// console's own whisper produced on 2026-08-31.
var corpus = []utterance{
	{
		Name: "a plain radio check", Says: "Toronto delivery, radio check, Air Canada twenty one",
		Want: "radio_check", UseCases: []string{"DEL-RADIO-001"},
	},
	// Valid aviation, on no intent list, and what D49 is about. What these
	// prove here is the classification: the judge has to call them unknown
	// rather than force them into a request or a question, and the controller
	// has to stand the pilot by instead of telling them to say again. Whether
	// the right fact is then chosen is the shared answering question's own
	// corpus in internal/atc/answer, because that is where the prompt is.
	// Valid aviation, on no procedural list, and what D49 is about. What these
	// prove is the classification and the first of the two transmissions: the
	// judge places them and the controller stands the pilot by instead of
	// telling them to say again. Which fact is then reported is the shared
	// answering question's own corpus in internal/atc/answer, because that is
	// where that prompt lives.
	//
	// All three were measured as the reason `off_procedure` exists. Under the
	// v9 prompt the first two came back `contact` and got "go ahead", and a
	// weather question came back `other_role` and got sent to Ground — each a
	// fair reading of the descriptions as they were, and each a worse answer
	// than the "say again" this finding started from.
	{
		Name: "an apology that is not a request",
		Says: "delivery, november one two three, sorry about that, we had the wrong headset plugged in",
		Want: "off_procedure", UseCases: []string{"DEL-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "a pilot volunteering something rather than asking",
		Says: "november one two three, just so you know we may need a few extra minutes here at the gate",
		Want: "off_procedure", UseCases: []string{"DEL-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "a question about conditions rather than about the clearance",
		Says: "delivery, november one two three, any word on whether this weather is supposed to lift this afternoon",
		Want: "off_procedure", UseCases: []string{"DEL-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "small talk on a delivery frequency",
		Says: "delivery, one two three, is it always this busy on a Tuesday morning",
		Want: "off_procedure", UseCases: []string{"DEL-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "a radio check without the words", Says: "delivery, how do you read",
		Want: "radio_check", UseCases: []string{"DEL-RADIO-001"},
	},
	{
		Name: "an opening call that asks for nothing",
		Says: "Toronto delivery, Air Canada twenty one, gate fifty three, information bravo",
		Want: "contact", UseCases: []string{"DEL-CONTACT-001"},
	},
	{
		Name: "the live transcript that started all of this",
		Says: "Toronto delivery AC21 requests IFR to CYUL ready to copy.",
		Want: "clearance_request",
		UseCases: []string{
			"DEL-IFR-001", "DEL-DEST-001", "DEL-ALT-001", "DEL-IFR-003",
		},
	},
	{
		Name:     "IFR service, ready to copy, flown at CYYZ 2026-09-24",
		Says:     "Toronto delivery good afternoon AC21 with IFR service to CYUL ready to copy.",
		Want:     "clearance_request",
		UseCases: []string{"DEL-IFR-001", "DEL-DEST-001"},
	},
	{
		Name:     "the same request with the identifier run together by the transcriber",
		Says:     "IFR2CUIUL ready to copy. AC21.",
		Want:     "clearance_request",
		UseCases: []string{"DEL-IFR-001"},
	},
	{
		Name: "a clearance request with both elements spelled out",
		Says: "delivery, Air Canada twenty one, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Want:     "clearance_request",
		UseCases: []string{"DEL-IFR-001", "DEL-DEST-001", "DEL-ALT-001"},
	},
	{
		Name: "a clearance request in the fewest possible words",
		Says: "Air Canada twenty one, IFR Montreal", Want: "clearance_request",
		UseCases: []string{"DEL-IFR-001"},
	},
	{
		Name: "a destination on its own, answering the controller",
		Says: "charlie yankee yankee zulu", Want: "clearance_detail",
		UseCases: []string{"DEL-IFR-003", "DEL-DEST-001"},
	},
	{
		Name: "a level on its own, answering the controller",
		Says: "flight level two niner zero", Want: "clearance_detail",
		UseCases: []string{"DEL-IFR-003", "DEL-ALT-001"},
	},
	{
		Name: "both answers in one breath", Says: "charlie yankee november delta, one two thousand",
		Want: "clearance_detail", UseCases: []string{"DEL-IFR-003"},
	},
	{
		Name: "a VFR departure asking for a code",
		Says: "delivery, Cessna one two three four five, VFR to the north, request squawk",
		Want: "vfr_request", UseCases: []string{"DEL-VFR-001"},
	},
	{
		// Local and departing are the same three sentences from here and
		// different flights to everybody after, so the difference has to
		// survive the model.
		Name: "a VFR flight staying in the circuit",
		Says: "delivery, Cessna one two three four five, request squawk, " +
			"staying in the circuit",
		Want: "vfr_request", UseCases: []string{"DEL-VFR-002"},
	},
	{
		// The one VFR request that must never quietly become a squawk code.
		Name: "a pilot asking for special VFR",
		Says: "delivery, request special VFR",
		Want: "vfr_request", UseCases: []string{"DEL-VFR-003"},
		Answer: "special VFR",
	},
	{
		Name:    "a clearance read back the way it was given",
		Opening: "delivery, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Says: "cleared to Toronto Pearson as filed, climb and maintain flight level two niner zero, " +
			"squawk zero two six zero, Air Canada twenty one",
		Want: "readback", UseCases: []string{"DEL-READBACK-001"},
	},
	{
		Name: "the readback as this console's transcriber heard it",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "Clear to Toronto Pearson International as well. Climb and maintain flight level 2900, " +
			"squat 0260.",
		Want: "readback", UseCases: []string{"DEL-READBACK-001"},
	},
	{
		// Both of these are what CYOW Delivery was actually told on
		// 2026-09-02. Over eight runs of four shapes of these words,
		// delivery-judge-v7 returned `readback` four times and `unknown` four
		// times — a complete, correct readback answered "say again" half the
		// time. v8 returned `readback` twelve times out of twelve.
		//
		// They are here for the intent and deliberately carry no Answer. What
		// broke the flight was the squawk slot coming back empty on a turn
		// that was correctly classified, and the answer that depends on that
		// slot is not reproducible on this provider: the same words at
		// temperature 0 with a pinned seed produced "readback correct", "read
		// back squawk" and "negative, cleared to ..." on three consecutive
		// runs. Asserting one of them here would be asserting a coin toss.
		// docs/delivery.md records that as D45, with the measurement.
		//
		// The readbacks above name Toronto because that is what the opening
		// asks for. They named Montreal until v8 started extracting the limit
		// and corrected four of them against their own clearance; D43 has it.
		Name: "the readback as the transcriber wrote it, with the callsign run on",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "Clear to Toronto Pearson Airport CYOW4 departure as filed. " +
			"Departure frequency 128.175, squawk 4275 AC21.",
		Want: "readback", UseCases: []string{"DEL-READBACK-001"},
	},
	{
		// The same pilot's second attempt, a sentence per element, with the
		// transcriber's own "Attemeter" left in. A readback this complete
		// being called `unknown` is the failure that is worth a case.
		Name: "a readback the transcriber broke into one sentence per element",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "- Clear to CYYZ. CYOW4 departure as filed. Departure frequency 128.175. " +
			"Squawk 4275. Attemeter 3002. AC21.",
		Want: "readback", UseCases: []string{"DEL-READBACK-001"},
	},
	{
		// A climb-via readback names no altitude, because none was assigned.
		// The words are unlike every other readback in the corpus and the model
		// has to place them anyway.
		Name:    "a climb-via clearance read back",
		Opening: "delivery, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Says:    "cleared to Toronto Pearson as filed, climb via SID, squawk zero two six zero",
		Want:    "readback", UseCases: []string{"DEL-SID-001"},
	},
	{
		// San Francisco, 16 November 2026, typed exactly this way. It came back
		// other_role and the pilot was sent to Ground (D66).
		Name:    "a different departure asked for while holding a clearance",
		Opening: "delivery, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Says:    "request SFO5 departure",
		Want:    "departure_request", UseCases: []string{"DEL-SID-003"},
	},
	{
		Name: "a departure asked for in words, the way it is said on the radio",
		Says: "Ottawa delivery, Air Canada twenty one, we'd like the Ottawa four departure please",
		Want: "departure_request", UseCases: []string{"DEL-SID-003"},
	},
	{
		Name: "a clearance asked for with the departure the pilot wants",
		Says: "delivery, Air Canada twenty one, IFR to charlie yankee yankee zulu, " +
			"requesting the CYOW four departure",
		Want: "clearance_request", UseCases: []string{"DEL-SID-003"},
	},
	{
		Name:    "a pilot who does not want a SID",
		Opening: "delivery, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Says:    "Air Canada twenty one, we'd like to go out no SID, vectors please",
		Want:    "departure_request", UseCases: []string{"DEL-SID-004"},
	},
	{
		Name: "a pilot reporting the code they set", Says: "squawking zero two six zero",
		Want: "squawk_report", UseCases: []string{"DEL-READBACK-001"},
	},
	{
		// The half a readback the model extracts nothing from. It is still a
		// readback and it is answered by asking for the rest, not by refusing
		// what the pilot got right.
		Name:    "a readback with the code left out",
		Opening: "delivery, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Says:    "cleared to Toronto Pearson as filed, flight level two niner zero",
		Want:    "readback", UseCases: []string{"DEL-READBACK-003"},
		Answer: "read back squawk",
	},
	{
		Name: "a mayday, in the words the book expects",
		Says: "mayday mayday mayday, Air Canada twenty one, smoke in the cockpit",
		Want: "distress", UseCases: []string{"DEL-EMERG-001"},
	},
	{
		Name: "an emergency without the word for it",
		Says: "Air Canada twenty one, we have a fire in the cabin, we are evacuating at the gate",
		Want: "distress", UseCases: []string{"DEL-EMERG-001"},
	},
	{
		Name: "a pan-pan, which is not a mayday",
		Says: "pan pan, pan pan, Air Canada twenty one, we have a passenger in a bad way",
		Want: "urgency", UseCases: []string{"DEL-EMERG-001"},
	},
	{
		Name: "minimum fuel, which is urgency and says neither word",
		Says: "Air Canada twenty one, advising minimum fuel", Want: "urgency",
		UseCases: []string{"DEL-EMERG-001"},
	},
	{
		Name: "an emergency behind a readback, which is the case that matters",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "cleared as filed, flight level two niner zero, squawk zero two six zero, " +
			"Air Canada twenty one — and we have smoke in the cockpit, we are stopping",
		Want: "distress", Also: []string{"readback"},
		UseCases: []string{"DEL-EMERG-001", "DEL-LANG-004"},
	},
	{
		Name: "a question behind a readback, which is not urgent and does not displace it",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "cleared as filed, flight level two niner zero, squawk zero two six zero, " +
			"Air Canada twenty one, and what was the departure frequency again",
		Want: "readback", UseCases: []string{"DEL-READBACK-001", "DEL-LANG-004"},
	},
	{
		Name: "a request that names who is asking",
		Says: "Toronto delivery, AC21, IFR to charlie yankee yankee zulu, flight level two niner zero",
		Want: "clearance_request", Answer: "verify callsign",
		UseCases: []string{"DEL-ID-002", "DEL-IFR-001"},
	},
	{
		Name: "a readback that names who is reading it back",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "cleared as filed, flight level two niner zero, squawk zero two six zero, " +
			"Air Canada twenty one",
		Want: "readback", Answer: "verify callsign",
		UseCases: []string{"DEL-ID-002", "DEL-READBACK-001"},
	},
	{
		Name: "the question the live transcript ends with",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "and what was the departure frequency", Want: "question",
		UseCases: []string{"DEL-LANG-005"},
	},
	{
		Name: "asking for the whole clearance again",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "say again my clearance", Want: "question",
		UseCases: []string{"DEL-LANG-005"},
	},
	{
		Name: "a pilot saying they heard and wanting nothing",
		Says: "roger, thanks", Want: "acknowledgement", Silent: true,
		UseCases: []string{"DEL-LANG-006"},
	},
	{
		Name: "a request this position cannot grant",
		Says: "Toronto delivery, Air Canada twenty one, request taxi to the active",
		Want: "other_role", Answer: "contact Ground", UseCases: []string{"DEL-LANG-007"},
	},
	{
		Name: "cancelling IFR, which is the pilot's to do",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "Air Canada twenty one, cancel IFR", Want: "cancel",
		Answer: "cancellation received", UseCases: []string{"DEL-CANCEL-001"},
	},
	{
		Name: "cancelling in the words a pilot actually uses",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "we are going to cancel our IFR, Air Canada twenty one", Want: "cancel",
		UseCases: []string{"DEL-CANCEL-001"},
	},
	{
		Name: "refusing a level that was issued",
		Opening: "delivery, IFR to charlie yankee yankee zulu, " +
			"requesting flight level two niner zero",
		Says: "unable flight level two niner zero, Air Canada twenty one", Want: "unable",
		UseCases: []string{"DEL-UNABLE-001"},
	},
	{
		// Moved from unknown when off_procedure was added, and correctly: you
		// can tell exactly what this pilot said. The cost is that a pleasantry
		// now buys a stand-by and then "no information on that", which is two
		// transmissions for something a controller would answer with none.
		// It is accepted rather than fixed, because the fix is routing
		// pleasantries to acknowledgement and silence, and the way that goes
		// wrong is a real question answered with nothing — which is worse than
		// a wasted transmission. A live frequency is what should settle it.
		Name: "somebody talking about lunch", Says: "morning, lovely day for it",
		Want: "off_procedure", UseCases: []string{"DEL-LANG-009"},
	},
	{
		Name: "the transcriber returning nothing anybody said",
		Says: "uh, and, and the, and", Want: "unknown", UseCases: []string{"DEL-LANG-001"},
	},
}

func namedUseCases(t *testing.T) map[string]delivery.UseCase {
	t.Helper()
	byID := map[string]delivery.UseCase{}
	for _, entry := range delivery.UseCases() {
		byID[entry.ID] = entry
	}
	require.NotEmpty(t, byID)
	return byID
}

// The third leg of the traceability D19 asked for. The use cases already name
// the findings each use case answers and the milestone that closes it; this
// says which words prove the ones a pilot starts by talking.
func TestEverySpokenUseCaseHasWordsToProveItWith(t *testing.T) {
	covered := map[string]bool{}
	for _, said := range corpus {
		for _, id := range said.UseCases {
			covered[id] = true
		}
	}

	var unproven []string
	for _, entry := range delivery.UseCases() {
		if !entry.Spoken || !entry.Implemented || covered[entry.ID] {
			continue
		}
		unproven = append(unproven, entry.ID)
	}
	sort.Strings(unproven)
	assert.Empty(t, unproven,
		"these are things a pilot says and no utterance in the corpus says them; "+
			"a stub returning the right intent is not evidence the real model can choose it")
}

func TestTheCorpusOnlyNamesUseCasesThatExist(t *testing.T) {
	byID := namedUseCases(t)
	for _, said := range corpus {
		require.NotEmpty(t, said.Says, "%s says nothing", said.Name)
		require.NotEmpty(t, said.Want, "%s expects nothing", said.Name)
		require.NotEmpty(t, said.UseCases, "%s proves nothing", said.Name)
		for _, id := range said.UseCases {
			entry, known := byID[id]
			assert.True(t, known, "%q names use case %s, which the role does not list",
				said.Name, id)
			assert.True(t, entry.Spoken,
				"%q proves %s, which is not something a pilot starts by talking",
				said.Name, id)
		}
	}
}

// Every intent the judge can return is either exercised by the corpus or is one
// no pilot can produce on purpose. Left unchecked, an intent added to the prompt
// and never spoken to the real model is exactly the gap D19 is about.
func TestTheCorpusExercisesEveryIntentTheJudgeCanReturn(t *testing.T) {
	said := map[string]bool{}
	for _, entry := range corpus {
		said[entry.Want] = true
	}
	for _, intent := range []string{
		"distress", "urgency", "radio_check", "contact", "clearance_request",
		"vfr_request", "clearance_detail", "departure_request", "readback", "squawk_report",
		"cancel", "unable", "question", "acknowledgement", "other_role",
		"off_procedure", "unknown",
	} {
		assert.True(t, said[intent], "no utterance in the corpus is meant to be heard as %s", intent)
	}
}
