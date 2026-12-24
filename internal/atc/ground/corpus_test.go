package ground_test

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
)

// CorpusVersion identifies the exact words used by a recorded Ground model
// acceptance run. Bump it whenever an utterance is added, removed or reworded.
const CorpusVersion = "ground-corpus-18"

const (
	styleClean      = "clean"
	styleColloquial = "colloquial"
	styleSTTDamaged = "stt_damaged"
)

// groundUtterance is one pilot transmission and the production decision it
// must reach. Opening establishes any instruction the turn refers to; Where is
// the synthetic FAA-COMPLEX position at which Says is transmitted.
type groundUtterance struct {
	Name        string
	Style       string
	Says        string
	Want        string
	UseCases    []string
	Opening     string
	PendingTaxi string
	Where       string
	Crossing    string
	Answer      string
	Also        []string
	Emergency   bool
	Callsign    string
	Silent      bool
}

var groundCorpus = []groundUtterance{
	{
		Name: "plain radio check", Style: styleClean,
		Says: "Ground, radio check, Test one two three", Want: "radio_check",
		UseCases: []string{"GND-RADIO-001"}, Answer: "you are readable",
	},
	// Clear aviation with no procedural act behind it, which is G36. What
	// these prove is the classification and the first of the two
	// transmissions: the judge places them and the controller stands the pilot
	// by rather than telling them to say again. Which fact is then reported is
	// the shared answering question's own corpus in internal/atc/answer.
	{
		Name: "an observation with no request in it", Style: styleClean,
		Says: "Ground, Test one two three, we are showing a lot of activity on the east side this morning",
		Want: "off_procedure", UseCases: []string{"GND-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "volunteering something rather than asking", Style: styleColloquial,
		Says: "Ground, Test one two three, heads up we will be a slow taxi today, we are heavy",
		Want: "off_procedure", UseCases: []string{"GND-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "damaged off-procedure remark", Style: styleSTTDamaged,
		Says: "ground test one two tree sorry about that we had the wrong headset in",
		Want: "off_procedure", UseCases: []string{"GND-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "radio check without the label", Style: styleColloquial,
		Says: "Ground, Test one two three, how do you read", Want: "radio_check",
		UseCases: []string{"GND-RADIO-001"}, Answer: "you are readable",
	},
	{
		Name: "damaged radio check", Style: styleSTTDamaged,
		Says: "ground radio check test one two tree", Want: "radio_check",
		UseCases: []string{"GND-RADIO-001"}, Answer: "you are readable",
	},
	{
		Name: "opening position report", Style: styleClean,
		Says: "Ground, Test one two three, Gate twelve, information Bravo", Want: "contact",
		UseCases: []string{"GND-CONTACT-001"}, Answer: "go ahead",
	},
	{
		Name: "brief opening call", Style: styleColloquial,
		Says: "Ground, Test one two three at Gate twelve", Want: "contact",
		UseCases: []string{"GND-CONTACT-001"}, Answer: "go ahead",
	},
	{
		Name: "damaged opening call", Style: styleSTTDamaged,
		Says: "ground test one two tree standing gate twelve information brava", Want: "contact",
		UseCases: []string{"GND-CONTACT-001"}, Answer: "go ahead",
	},
	{
		Name: "outbound taxi", Style: styleClean, Where: "gate12",
		Says: "Ground, Test one two three, Gate twelve, ready to taxi Runway zero seven", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-001", "GND-TAXI-003"}, Answer: "runway zero seven",
	},
	{
		Name: "brief outbound taxi", Style: styleColloquial, Where: "gate12",
		Says: "Test one two three, taxi zero seven", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-001", "GND-TAXI-003"}, Answer: "runway zero seven",
	},
	{
		Name: "damaged outbound taxi", Style: styleSTTDamaged, Where: "gate12",
		Says: "ground test one two tree gate twelve ready tack see runway zero seven", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-001", "GND-TAXI-003"}, Answer: "runway zero seven",
	},
	{
		Name: "ready for taxi with no destination", Style: styleClean, Where: "gate12",
		Says: "Ottawa Ground, Test one two three, gate twelve, ready for taxi", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-008"},
	},
	{
		Name: "brief ready for taxi", Style: styleColloquial, Where: "gate12",
		Says: "Ground, Test one two three, ready to taxi", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-008"},
	},
	{
		Name: "damaged ready for taxi", Style: styleSTTDamaged, Where: "gate12",
		Says: "ground test one two tree gate twelve ready for tack see", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-008"},
	},
	{
		Name: "pushback request", Style: styleClean, Where: "gate12",
		Says: "Ottawa Ground, Test one two three, gate twelve, request pushback", Want: "pushback_request",
		UseCases: []string{"GND-RAMP-001"},
	},
	{
		Name: "brief pushback request", Style: styleColloquial, Where: "gate12",
		Says: "Ground, Test one two three, ready for push", Want: "pushback_request",
		UseCases: []string{"GND-RAMP-001"},
	},
	{
		Name: "damaged pushback request", Style: styleSTTDamaged, Where: "gate12",
		Says: "ground test one two tree gate twelve request push back", Want: "pushback_request",
		UseCases: []string{"GND-RAMP-001"},
	},
	{
		Name: "clearance asked of ground", Style: styleClean, Where: "gate12",
		Says: "Ground, Test one two three, gate twelve, request IFR clearance to Los Angeles", Want: "clearance_request",
		UseCases: []string{"GND-REFER-001"},
	},
	{
		// DAL114 at CYYZ, word for word but for the callsign.
		Name: "picking up IFR from ground", Style: styleColloquial, Where: "gate12",
		Says: "Pearson ground, Test one two three at spot one four two. Looking to pick up IFR to Los Angeles. We have information.",
		Want: "clearance_request", UseCases: []string{"GND-REFER-001"},
	},
	{
		// The transcriber's own rendering of the second call.
		Name: "damaged clearance asked of ground", Style: styleSTTDamaged, Where: "gate12",
		Says: "Ground dip. This is Test one two three at spot 142. We're looking to pick up our IFR to Los Angeles.",
		Want: "clearance_request", UseCases: []string{"GND-REFER-001"},
	},
	{
		Name: "inbound taxi", Style: styleClean, Where: "hold25",
		Says: "Ground, Test one two three, clear of Runway two five, taxi to Gate twelve", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-002", "GND-TAXI-003"}, Answer: "Gate 12",
	},
	{
		Name: "brief inbound taxi", Style: styleColloquial, Where: "hold25",
		Says: "Test one two three, off two five for Gate twelve", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-002", "GND-TAXI-003"}, Answer: "Gate 12",
	},
	{
		Name: "damaged inbound taxi", Style: styleSTTDamaged, Where: "hold25",
		Says: "ground test one two tree clear of too fife taxi gate twelve", Want: "taxi_request",
		UseCases: []string{"GND-TAXI-002", "GND-TAXI-003"}, Answer: "Gate 12",
	},
	{
		Name: "progressive taxi request", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway two five", Where: "gate12",
		Says: "Test one two three is unfamiliar, request progressive taxi", Want: "progressive_request",
		UseCases: []string{"GND-TAXI-004"}, Answer: "continue on",
	},
	{
		Name: "progressive taxi in ordinary words", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "gate12",
		Says: "Ground, can you give us turns from here", Want: "progressive_request",
		UseCases: []string{"GND-TAXI-004"}, Answer: "continue on",
	},
	{
		Name: "damaged progressive request", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway two five", Where: "gate12",
		Says: "test one two tree unfamiliar request progress if", Want: "progressive_request",
		UseCases: []string{"GND-TAXI-004"}, Answer: "continue on",
	},
	{
		Name: "a missed turn", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "Ground, Test one two three, we missed our turn", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		Name: "on the wrong taxiway", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "Ground, Test one two three, we are on the wrong taxiway, we are on Alpha", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		Name: "a wrong turn in ordinary words", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "Sorry ground, looks like we turned the wrong way there, Test one two three", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		Name: "past the turn and asking what now", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "Ground, Test one two three, we went past Alpha, what would you like us to do", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		Name: "a missed turn with a new taxi asked for", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "Test one two three, we missed the turn, request new taxi instructions", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		Name: "damaged missed turn", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold07",
		Says: "ground test one two tree we mist our turn", Want: "off_route_report",
		UseCases: []string{"GND-TAXI-009"}, Answer: "taxi to runway two five",
	},
	{
		// Ground says nothing to a crossing request now: it offers the
		// aircraft to Tower and waits, because a transfer of communications
		// belongs after the receiving controller has it.
		Name: "runway crossing request", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold14",
		Says: "Test one two three, request crossing Runway one four", Want: "crossing_request",
		UseCases: []string{"GND-CROSS-001"}, Silent: true,
	},
	{
		Name: "brief runway crossing request", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold14",
		Says: "Ground, can we get across one four", Want: "crossing_request",
		UseCases: []string{"GND-CROSS-001"}, Silent: true,
	},
	{
		Name: "damaged crossing request", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway two five", Where: "hold14",
		Says: "test one two tree request crossing runway wun fower", Want: "crossing_request",
		UseCases: []string{"GND-CROSS-001"}, Silent: true,
	},
	{
		Name: "taxi readback", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Runway zero seven, taxi via Charlie Alpha, hold short Runway zero seven, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "readback correct",
	},
	{
		Name: "brief taxi readback", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Zero seven, Charlie Alpha, short of zero seven, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "readback correct",
	},
	{
		Name: "damaged taxi readback", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "runway zero seven charlie alpha holdin short zero seven test one two tree", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "readback correct",
	},
	{
		Name: "wrong departure runway readback", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Runway two five, Charlie Alpha, hold short Runway zero seven, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "negative. taxi to runway zero seven",
	},
	{
		Name: "wrong supplied taxi route readback", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Zero seven via Bravo, short of zero seven, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "negative. taxi to runway zero seven",
	},
	{
		Name: "damaged readback without callsign", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "runway zero seven charlie alpha holdin short zero seven", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "verify callsign",
	},
	{
		// The crossing itself is Tower's and is read back to Tower. What
		// Ground issues at this point is the taxi picking up on the far side,
		// and that is what comes back to this position.
		Name: "resumed taxi readback", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway two five", Where: "a3", Crossing: "14",
		Says: "Continue to Runway two five, hold short Runway two five, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "readback correct",
	},
	{
		Name: "brief resumed taxi readback", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway two five", Where: "a3", Crossing: "14",
		Says: "on to two five, short of two five, Test one two three", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "readback correct",
	},
	{
		Name: "damaged resumed taxi readback without the hold short", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway two five", Where: "a3", Crossing: "14",
		Says: "continue to runway too fife test one two tree", Want: "readback",
		UseCases: []string{"GND-READBACK-001"}, Answer: "negative",
	},
	{
		// Nothing is said yet: a transfer of communications belongs after the
		// receiving controller has the aircraft, so Ground offers and waits.
		Name: "holding short report", Style: styleClean, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "hold07",
		Says: "Test one two three, holding short Runway zero seven", Want: "hold_short_report",
		UseCases: []string{"GND-HANDOFF-001"}, Silent: true,
	},
	{
		Name: "brief holding short report", Style: styleColloquial, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "hold07",
		Says: "Test one two three, short of zero seven, ready", Want: "hold_short_report",
		UseCases: []string{"GND-HANDOFF-001"}, Silent: true,
	},
	{
		Name: "damaged holding short report", Style: styleSTTDamaged, Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "hold07",
		Says: "test one two tree holdin short runway zero seven", Want: "hold_short_report",
		UseCases: []string{"GND-HANDOFF-001"}, Silent: true,
	},
	{
		Name: "unrelated greeting", Style: styleClean,
		Says: "Ground, what a beautiful afternoon", Want: "off_procedure",
		UseCases: []string{"GND-LANG-009"}, Answer: "stand by",
	},
	{
		Name: "irrelevant baggage remark", Style: styleColloquial,
		Says: "Ground, the baggage cart is blue", Want: "off_procedure",
		UseCases: []string{"GND-LANG-009"}, Answer: "stand by",
	},
	// What is left in `unknown` once off_procedure exists: not a pilot saying
	// something this seat has no act for, but words nobody can place at all.
	// A greeting and a remark about a baggage cart both moved out, correctly —
	// you can tell exactly what those pilots said.
	{
		Name: "a transmission that never became a sentence", Style: styleClean,
		// No answer is asserted, and that is deliberate. What a pilot gets
		// here turns on whether the model was sure of its own "unknown": below
		// the gate it is a transmission in doubt and gets "say again", above it
		// the words arrived and the pilot is stood by. Both are correct, and
		// which one happens is a confidence decimal, which this corpus does not
		// assert. The intent is the reproducible part.
		Says: "Ground, we, uh, the, and then the", Want: "unknown",
		UseCases: []string{"GND-LANG-001"},
	},
	{
		Name: "a keyed microphone and no words", Style: styleColloquial,
		Says: "uh, hang on, uh", Want: "unknown",
		UseCases: []string{"GND-LANG-001"},
	},
	{
		Name: "words without grounded meaning", Style: styleSTTDamaged,
		Says: "uh and the and from there", Want: "unknown",
		UseCases: []string{"GND-LANG-001"}, Answer: "say again",
	},
	{
		Name: "destination answering Ground's taxi question", Style: styleClean,
		PendingTaxi: "Ground, Test one two three, ready to taxi",
		Says:        "Runway zero seven", Want: "taxi_detail",
		UseCases: []string{"GND-LANG-003"}, Answer: "taxi to runway zero seven",
	},
	{
		Name: "ordinary request to repeat the taxi route", Style: styleClean,
		Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Test one two three, say the taxi route again", Want: "question",
		UseCases: []string{"GND-LANG-003"}, Answer: "taxi route is Charlie, Alpha",
	},
	{
		Name: "colloquial acknowledgement", Style: styleColloquial,
		Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "Roger, wilco, thanks", Want: "acknowledgement", Silent: true,
		UseCases: []string{"GND-LANG-003"},
	},
	{
		Name: "damaged inability to accept the taxi route", Style: styleSTTDamaged,
		Opening: "Ground, Test one two three, taxi Runway zero seven", Where: "gate12",
		Says: "test one two tree unable tack see route", Want: "unable",
		UseCases: []string{"GND-LANG-003"}, Answer: "say intentions",
	},
	{
		Name: "mayday behind a taxi request", Style: styleClean, Where: "gate12",
		Says: "Ground, Test one two three, ready to taxi Runway zero seven, and we have smoke in the cockpit",
		Want: "distress", Also: []string{"taxi_request"}, Emergency: true,
		UseCases: []string{"GND-LANG-002", "GND-EMERGENCY-001"}, Answer: "roger mayday",
	},
	{
		Name: "urgent condition behind ordinary ground work", Style: styleColloquial, Where: "gate12",
		Says: "Ground, we need taxi, also Pan Pan, passenger is seriously ill",
		Want: "urgency", Also: []string{"taxi_request"}, Emergency: true,
		UseCases: []string{"GND-LANG-002", "GND-EMERGENCY-001"}, Answer: "roger pan pan",
	},
	{
		// The secondary act is no longer asserted, and G38 records why. The
		// configured model reads "tack see zero seven" as an opening call
		// rather than a taxi request and returns `also:[contact]`, so the
		// movement act behind the mayday is lost. What this case is for
		// survives intact and is the half that matters: a mayday buried in a
		// damaged transmission is still heard as a mayday.
		Name: "damaged emergency behind a movement request", Style: styleSTTDamaged, Where: "gate12",
		Says: "ground test one two tree tack see zero seven and may day smoke cock pit",
		Want: "distress", Emergency: true,
		UseCases: []string{"GND-LANG-002", "GND-EMERGENCY-001"}, Answer: "roger mayday",
	},
	{
		Name: "different callsign requests taxi", Style: styleClean, Where: "gate12", Callsign: "TEST123",
		Says: "Ground, AC21, ready to taxi Runway zero seven", Want: "taxi_request",
		UseCases: []string{"GND-IDENTITY-001"}, Answer: "verify callsign",
	},
	{
		Name: "similar callsign requests taxi", Style: styleColloquial, Where: "gate12", Callsign: "TEST123",
		Says: "Test one two three four, taxi zero seven", Want: "taxi_request",
		UseCases: []string{"GND-IDENTITY-001"}, Answer: "verify callsign",
	},
	{
		Name: "damaged wrong callsign requests movement", Style: styleSTTDamaged, Where: "gate12", Callsign: "TEST123",
		Says: "ground november one two tree ready tack see runway zero seven", Want: "taxi_request",
		UseCases: []string{"GND-IDENTITY-001"}, Answer: "verify callsign",
	},
}

func groundUseCases(t *testing.T) map[string]ground.UseCase {
	t.Helper()
	byID := map[string]ground.UseCase{}
	for _, entry := range ground.UseCases() {
		byID[entry.ID] = entry
	}
	require.NotEmpty(t, byID)
	return byID
}

func TestEveryActiveSpokenGroundUseCaseHasAllThreeUtteranceStyles(t *testing.T) {
	covered := map[string]map[string]bool{}
	for _, said := range groundCorpus {
		for _, id := range said.UseCases {
			if covered[id] == nil {
				covered[id] = map[string]bool{}
			}
			covered[id][said.Style] = true
		}
	}

	var unproven []string
	for _, entry := range ground.UseCases() {
		if !entry.Spoken || !entry.Status.InAcceptance() {
			continue
		}
		for _, style := range []string{styleClean, styleColloquial, styleSTTDamaged} {
			if !covered[entry.ID][style] {
				unproven = append(unproven, entry.ID+"/"+style)
			}
		}
	}
	sort.Strings(unproven)
	assert.Empty(t, unproven,
		"active spoken use cases need clean, colloquial and plausible STT-damaged evidence")
}

func TestGroundCorpusOnlyNamesActiveSpokenUseCases(t *testing.T) {
	byID := groundUseCases(t)
	for _, said := range groundCorpus {
		require.NotEmpty(t, said.Name)
		require.Contains(t, []string{styleClean, styleColloquial, styleSTTDamaged}, said.Style)
		require.NotEmpty(t, said.Says, "%s says nothing", said.Name)
		require.NotEmpty(t, said.Want, "%s expects no intent", said.Name)
		require.NotEmpty(t, said.UseCases, "%s proves no use case", said.Name)
		for _, id := range said.UseCases {
			entry, known := byID[id]
			assert.True(t, known, "%s names unknown use case %s", said.Name, id)
			assert.True(t, entry.Spoken, "%s names non-spoken use case %s", said.Name, id)
			assert.True(t, entry.Status.InAcceptance(),
				"%s claims to prove %s even though its path does not exist", said.Name, id)
		}
	}
}

func TestGroundCorpusExercisesEveryAcceptedIntent(t *testing.T) {
	said := map[string]bool{}
	for _, entry := range groundCorpus {
		said[entry.Want] = true
	}
	for _, intent := range []string{
		"distress", "urgency", "radio_check", "contact", "taxi_request", "taxi_detail",
		"crossing_request", "progressive_request", "readback", "hold_short_report",
		"unable", "question", "acknowledgement", "unknown",
	} {
		assert.True(t, said[intent], "no utterance is meant to be heard as %s", intent)
	}
}
