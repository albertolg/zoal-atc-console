package readback

import "testing"

// Recorded model answers that contradict themselves: an object calling the
// transponder code wrong while quoting 6477 as both the expected value and the
// heard one, prose noticing, and a second object saying correct. The last
// object is the model's answer.
func TestLiveSelfCorrectingAnswerTakesTheModelsFinalWord(t *testing.T) {
	for name, text := range map[string]string{
		"first attempt": "```json\n{\"verdict\":\"incorrect\",\"confidence\":1.0,\"element\":\"squawk\",\"expected\":\"6477\",\"heard\":\"6477\",\"missing\":false}\n```\n\n*(Self-correction: Upon reviewing the logic of \"What makes it incorrect\" - A value said differently from the one the controller gave (e.g., 6477 vs 6477 is not different, but a transcription error or missing/wrong digit). Wait, looking closely at the prompt's provided example for squawk: Controller 4776, Pilot 4775 = incorrect. In this case, Controller 6477, Pilot 6477 (Squat/Squawk) is correct.)*\n\n**Wait, re-evaluating:**\nController: 6477\nPilot: 6477 (spoken as \"Squat\")\nThese are identical. Therefore, the verdict should be **correct**.\n\n```json\n{\"verdict\":\"correct\",\"confidence\":1.0,\"element\":\"\",\"expected\":\"\",\"heard\":\"\",\"missing\":false}\n```",
		"reissue":       "```json\n{\"verdict\":\"incorrect\",\"confidence\":0.9, \"element\":\"squawk\",\"expected\":\"6477\",\"heard\":\"6477\",\"missing\":false}\n```\n\n*Correction: Upon reviewing the rules, 6477 vs 6477 is a match.*\nController: six four seven seven (6477)\nPilot: 6477\nThey match.\n\nVerdict should be correct.\n\n```json\n{\"verdict\":\"correct\",\"confidence\":1.0,\"element\":\"\",\"expected\":\"\",\"heard\":\"\",\"missing\":false}\n```",
	} {
		t.Run(name, func(t *testing.T) {
			verdict := parse(text)
			if !verdict.Correct() {
				t.Fatalf("readback of a correct clearance came back %q (element %q, expected %q, heard %q)",
					verdict.Result, verdict.Element, verdict.Expected, verdict.Heard)
			}
		})
	}
}

// A model that calls a value wrong and quotes the same value twice has named no
// difference, but has not said the readback was right either.
func TestIncorrectThatNamesNoDifferenceIsUnverified(t *testing.T) {
	verdict := parse(`{"verdict":"incorrect","confidence":1.0,"element":"squawk","expected":"6477","heard":"6477","missing":false}`)
	if verdict.Result != Unverified {
		t.Fatalf("self-contradictory verdict came back %q, want %q", verdict.Result, Unverified)
	}
}

// A real difference is still incorrect.
func TestRealDifferenceIsStillIncorrect(t *testing.T) {
	verdict := parse(`{"verdict":"incorrect","confidence":0.94,"element":"squawk","expected":"4776","heard":"4775","missing":false}`)
	if verdict.Result != Incorrect || verdict.Heard != "4775" {
		t.Fatalf("got %q heard %q, want incorrect 4775", verdict.Result, verdict.Heard)
	}
}

// A missing element quotes nothing as heard and is not self-contradictory.
func TestMissingElementIsStillIncorrect(t *testing.T) {
	verdict := parse(`{"verdict":"incorrect","confidence":0.9,"element":"hold_short","expected":"32","heard":"","missing":true}`)
	if verdict.Result != Incorrect || !verdict.Missing {
		t.Fatalf("got %q missing %v, want incorrect missing", verdict.Result, verdict.Missing)
	}
}

// Prose with no object in it is not an answer.
func TestProseWithoutAnObjectIsUnverified(t *testing.T) {
	if verdict := parse("I think the pilot said it back fine."); verdict.Result != Unverified {
		t.Fatalf("got %q, want %q", verdict.Result, Unverified)
	}
}

// "One two thousand (12000)" and "12000" are different words for one altitude,
// so the values have to be compared as numbers. A verdict that quotes one
// number on both sides names no difference.
func TestAnIncorrectThatQuotesOneAltitudeTwiceIsUnverified(t *testing.T) {
	verdict := parse(`{"verdict":"incorrect","confidence":1.0,"element":"altitude",` +
		`"expected":"one two thousand (12000)","heard":"12000","missing":false}`)
	if verdict.Result != Unverified {
		t.Fatalf("got %q, want %q — the verdict named one altitude as both sides",
			verdict.Result, Unverified)
	}
}

func TestSpokenNumbersAreComparedByValue(t *testing.T) {
	same := [][2]string{
		{"one two thousand (12000)", "12000"},
		{"one two thousand", "twelve thousand"},
		{"flight level three four zero", "34000"},
		{"flight level three four zero", "340"},
		{"five thousand", "5000"},
		{"one zero thousand", "10000"},
		{"niner thousand", "9000"},
	}
	for _, pair := range same {
		if !sameNumber(pair[0], pair[1]) {
			t.Errorf("sameNumber(%q, %q) = false, want true", pair[0], pair[1])
		}
	}
	differ := map[string]string{
		"one two thousand":             "13000",
		"12000":                        "1200",
		"flight level three four zero": "flight level two three zero",
		"4776":                         "4775",
		// Not numbers at all, so the string comparison decides.
		"runway 25": "runway 07",
	}
	for expected, heard := range differ {
		if sameNumber(expected, heard) {
			t.Errorf("sameNumber(%q, %q) = true, want false", expected, heard)
		}
	}
}

// A real altitude difference is still incorrect.
func TestAGenuineAltitudeMismatchSurvivesTheNumericGuard(t *testing.T) {
	verdict := parse(`{"verdict":"incorrect","confidence":0.95,"element":"altitude",` +
		`"expected":"one two thousand","heard":"one three thousand","missing":false}`)
	if verdict.Result != Incorrect {
		t.Fatalf("got %q, want %q", verdict.Result, Incorrect)
	}
}
