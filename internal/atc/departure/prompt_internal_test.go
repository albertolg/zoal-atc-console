package departure

import (
	"context"
	"strings"
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func spoke(text string) contract.Input {
	return contract.Input{
		EventID: "turn-1",
		Flight:  contract.FlightView{ID: "flight-a", Callsign: "AC21"},
		Station: contract.StationView{
			ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture,
		},
		Transcript: &contract.Transcript{Text: text, Confidence: 0.87},
	}
}

// The transmission being judged is the last thing in the prompt, said plainly.
//
// It used to be only inside the facts JSON, nested under "transcript" among the
// state and the station, and the model read the whole prompt as a briefing and
// asked for the pilot's words as if they were still to come. Three of four
// turns of a live departure came back as prose — "the actual input transcript
// from the pilot is missing" — so the aircraft was never identified, never
// vectored and never handed over.
func TestThePromptEndsWithTheTransmissionBeingJudged(t *testing.T) {
	var asked string
	module := New(Dependencies{Model: contract.LanguageModelFunc(
		func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
			asked = request.Prompt
			return contract.ModelResponse{
				Text: `{"intent":"check_in","confidence":0.95,"slots":{}}`,
			}, nil
		})})

	if _, err := module.judge(context.Background(), initialState(), 1,
		spoke("Ottawa Departure AC21 with you.")); err != nil {
		t.Fatalf("judge: %v", err)
	}

	tail := asked[strings.LastIndex(asked, "Pilot:"):]
	if !strings.Contains(tail, `"Ottawa Departure AC21 with you."`) {
		t.Fatalf("the transmission is not the last thing in the prompt; tail was %q", tail)
	}
	if !strings.HasSuffix(strings.TrimRight(asked, " "), "->") {
		t.Fatalf("the prompt does not end asking for the object; ends %q", asked[len(asked)-40:])
	}
	// And it is still in the facts, which is what the completion cache
	// fingerprints and what the state-aware intents read.
	if !strings.Contains(asked, `"transcript":{"text":"Ottawa Departure AC21 with you.`) {
		t.Fatal("the transcript is no longer in the controller facts")
	}
}

// Speech reaches the prompt as speech, and speech contains quotation marks.
func TestATranscriptWithQuotesDoesNotBreakOutOfThePromptLine(t *testing.T) {
	var asked string
	module := New(Dependencies{Model: contract.LanguageModelFunc(
		func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
			asked = request.Prompt
			return contract.ModelResponse{Text: `{"intent":"unknown","confidence":0.9,"slots":{}}`}, nil
		})})

	if _, err := module.judge(context.Background(), initialState(), 1,
		spoke(`he said "turn left" AC21`)); err != nil {
		t.Fatalf("judge: %v", err)
	}
	tail := asked[strings.LastIndex(asked, "Pilot:"):]
	if !strings.Contains(tail, `\"turn left\"`) {
		t.Fatalf("quotes in the transcript were not escaped on the prompt line: %q", tail)
	}
	if strings.Count(tail, "\n") != 1 {
		t.Fatalf("the transmission is not one line: %q", tail)
	}
}

// An answer that cannot be read is asked again once, because the configured
// model answers a judgement with prose often enough to lose a whole departure —
// and not deterministically, so the second ask is worth making.
func TestAnUnreadableAnswerIsAskedAgain(t *testing.T) {
	var ids []string
	module := New(Dependencies{Model: contract.LanguageModelFunc(
		func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
			ids = append(ids, request.ID)
			if len(ids) == 1 {
				return contract.ModelResponse{
					Text: "Please provide the pilot's words to be processed.",
				}, nil
			}
			return contract.ModelResponse{
				Text: `{"intent":"check_in","confidence":0.95,"slots":{}}`,
			}, nil
		})})

	judged, err := module.judge(context.Background(), initialState(), 1,
		spoke("Ottawa Departure AC21 with you."))
	if err != nil {
		t.Fatalf("judge: %v", err)
	}
	if judged.primary().Intent != intentCheckIn {
		t.Fatalf("intent %q, want %q", judged.primary().Intent, intentCheckIn)
	}
	if len(ids) != 2 {
		t.Fatalf("asked %d times, want 2", len(ids))
	}
	if ids[0] == ids[1] {
		t.Fatal("the second ask reused the first request ID, so the completion cache " +
			"would hand back the same unreadable text")
	}
}

// Twice and no more. A model that will not answer is a "say again", which is
// bounded and is what the role already does with an unreadable turn.
func TestTwoUnreadableAnswersGiveUp(t *testing.T) {
	asks := 0
	module := New(Dependencies{Model: contract.LanguageModelFunc(
		func(_ context.Context, _ contract.ModelRequest) (contract.ModelResponse, error) {
			asks++
			return contract.ModelResponse{Text: "I am ready. Please provide the transmission."}, nil
		})})

	if _, err := module.judge(context.Background(), initialState(), 1,
		spoke("Ottawa Departure AC21 with you.")); err == nil {
		t.Fatal("expected an error after two unreadable answers")
	}
	if asks != judgeAttempts {
		t.Fatalf("asked %d times, want %d", asks, judgeAttempts)
	}
}
