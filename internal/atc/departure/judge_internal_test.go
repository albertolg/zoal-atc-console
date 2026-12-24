package departure

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The model answers the question, reconsiders in prose, and answers it again.
// Its answer is the one it finished on.
//
// A live flight met this on a heading readback. The old parser took everything
// between the first brace and the last, which spans both objects and the
// argument between them, decoded as nothing, and became a "say again" at a
// pilot who had read the heading back perfectly.
func TestTheLastObjectIsTheJudgement(t *testing.T) {
	judged, err := parsePrimary("```json\n" +
		`{"intent":"unknown","confidence":0.9,"slots":{}}` + "\n```\n\n" +
		"*Correction: the pilot is repeating the heading they were just given, " +
		"so this is a readback and not an unknown.*\n\n```json\n" +
		`{"intent":"readback","confidence":0.95,"slots":{"heading_deg":"250"}}` + "\n```")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if judged.Intent != intentReadback {
		t.Fatalf("intent %q, want %q", judged.Intent, intentReadback)
	}
	if got := judged.Slot("heading_deg"); got != "250" {
		t.Fatalf("heading slot %q, want 250", got)
	}
}

// One object wrapped in prose is still the one object.
func TestAnObjectInTheMiddleOfProseIsFound(t *testing.T) {
	judged, err := parsePrimary(
		`Here is my answer: {"intent":"vector_request","confidence":0.94,"slots":{}} — hope that helps.`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if judged.Intent != intentVectorRequest {
		t.Fatalf("intent %q, want %q", judged.Intent, intentVectorRequest)
	}
}

// A last object that does not validate falls back to an earlier one that does,
// rather than losing the turn.
func TestAnUnusableLastObjectFallsBackToAUsableOne(t *testing.T) {
	judged, err := parsePrimary(
		`{"intent":"readback","confidence":0.95,"slots":{}}` + "\nand the schema, for reference: " +
			`{"intent":"radio_check|check_in","confidence":0.0,"slots":{},"also":[]}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if judged.Intent != intentReadback {
		t.Fatalf("intent %q, want %q", judged.Intent, intentReadback)
	}
}

// Prose with no object in it is not a judgement, and the turn becomes a
// "say again" rather than a guess.
func TestProseWithNoObjectIsNotAJudgement(t *testing.T) {
	if _, err := parseJudgement("I am not sure what the pilot meant."); err == nil {
		t.Fatal("expected an error for a judgement with no JSON object in it")
	}
}

// A brace inside a quoted value does not end the object early. The values here
// are transcribed speech and the recogniser writes whatever it hears.
func TestABraceInsideAValueDoesNotEndTheObject(t *testing.T) {
	judged, err := parsePrimary(
		`{"intent":"readback","confidence":0.95,"slots":{"altitude_ft":"8000","heard":"}"}}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := judged.Slot("altitude_ft"); got != "8000" {
		t.Fatalf("altitude slot %q, want 8000 — the object was cut short at the quoted brace", got)
	}
	if got := contract.JSONObjects(`{"a":"}"}`); len(got) != 1 || got[0] != `{"a":"}"}` {
		t.Fatalf("scanner split on a brace inside a string: %q", got)
	}
	if got := contract.JSONObjects(`{"a":"\\"}`); len(got) != 1 || got[0] != `{"a":"\\"}` {
		t.Fatalf("scanner mishandled an escaped backslash before the closing quote: %q", got)
	}
}

// Headings are assigned in five-degree steps, and north is three six zero.
func TestAssignableHeading(t *testing.T) {
	for computed, want := range map[int]int{
		249: 250, 247: 245, 248: 250, 250: 250,
		1: 360, 2: 360, 3: 5, 358: 360, 359: 360, 360: 360,
		90: 90, 92: 90, 93: 95,
	} {
		if got := assignableHeading(computed); got != want {
			t.Errorf("assignableHeading(%d) = %d, want %d", computed, got, want)
		}
	}
}

// parsePrimary is the act a reading answers, for tests about one act.
func parsePrimary(text string) (judgement, error) {
	heard, err := parseJudgement(text)
	if err != nil {
		return judgement{}, err
	}
	return heard.primary(), nil
}
