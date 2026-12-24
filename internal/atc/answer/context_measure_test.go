//go:build model

package answer_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// variant is how much of the flight goes beside the question.
type variant struct {
	name string
	of   func(answer.Situation) *answer.Situation
}

var variants = []variant{
	{"none", func(answer.Situation) *answer.Situation { return nil }},
	{"exchanges", func(s answer.Situation) *answer.Situation {
		return &answer.Situation{Recent: s.Recent}
	}},
	{"full", func(s answer.Situation) *answer.Situation { return &s }},
}

// TestMeasureAnswerContext is a measurement, not a gate: it asks every case
// under every variant and reports what each got right and what it cost. It
// fails nothing, because "none" is expected to miss the cases written for the
// others; the table is the result.
//
// ZOAL_ATC_MEASURE_CONTEXT=1 runs it, ZOAL_ATC_MEASURE_REPEATS asks each case
// more than once (this provider does not reproduce itself at temperature zero),
// and ZOAL_ATC_MEASURE_VARIANTS=none,full narrows it.
func TestMeasureAnswerContext(t *testing.T) {
	if os.Getenv("ZOAL_ATC_MEASURE_CONTEXT") == "" {
		t.Skip("set ZOAL_ATC_MEASURE_CONTEXT=1 to run the context measurement")
	}
	provider, name := llmtest.Open(t, perCase)
	repeats := 1
	if n, err := strconv.Atoi(os.Getenv("ZOAL_ATC_MEASURE_REPEATS")); err == nil && n > 0 {
		repeats = n
	}
	chosen := variants
	if only := os.Getenv("ZOAL_ATC_MEASURE_VARIANTS"); only != "" {
		chosen = nil
		for _, v := range variants {
			if strings.Contains(","+only+",", ","+v.name+",") {
				chosen = append(chosen, v)
			}
		}
	}
	cases := measured()
	t.Logf("corpus %s + %s against %s, %d repeats",
		ContextCorpusVersion, CorpusVersion, name, repeats)

	type tally struct {
		right, unanswered, asked int
		latency                  time.Duration
		misses                   []string
	}
	results := map[string]*tally{}
	grid := map[string]map[string]string{}
	for _, v := range chosen {
		score := &tally{}
		results[v.name] = score
		for _, this := range cases {
			if grid[this.Name] == nil {
				grid[this.Name] = map[string]string{}
			}
			marks := ""
			for attempt := 1; attempt <= repeats; attempt++ {
				asked := &live{provider: provider}
				ctx, cancel := context.WithTimeout(context.Background(), perCase)
				result, err := answer.Ask(ctx, answer.Request{
					Model: asked, Role: contract.RoleDelivery, Facts: this.Facts,
					Input: contract.Input{
						EventID: fmt.Sprintf("measure-%s-%s-%d", v.name, this.Name, attempt),
						Kind:    contract.InputPilotTranscript,
						Flight:  contract.FlightView{ID: "f-1", Callsign: "AC21"},
						Transcript: &contract.Transcript{
							Text: this.Said, Confidence: 0.9, TurnID: "turn-now",
						},
					},
					StateVersion: uint64(attempt),
					Situation:    v.of(this.Situation),
				})
				cancel()
				if err != nil {
					t.Fatalf("%s/%s: %v", v.name, this.Name, err)
				}
				score.asked++
				score.latency += asked.latency
				ok, why := judged(this.question, result)
				switch {
				case ok:
					score.right++
					marks += "✓"
				case result.Result == answer.Unanswered:
					score.unanswered++
					marks += "?"
					score.misses = append(score.misses, fmt.Sprintf("%s: unanswered (%s)", this.Name, asked.last))
				default:
					marks += "✗"
					score.misses = append(score.misses, fmt.Sprintf("%s: %s", this.Name, why))
				}
				t.Logf("%-9s %-58s %s %v in %s", v.name, this.Name,
					result.Result, result.Keys, asked.latency.Round(time.Millisecond))
			}
			grid[this.Name][v.name] = marks
		}
	}

	var table strings.Builder
	fmt.Fprintf(&table, "\n%-58s", "case")
	for _, v := range chosen {
		fmt.Fprintf(&table, " %-10s", v.name)
	}
	for _, this := range cases {
		fmt.Fprintf(&table, "\n%-58s", this.Name)
		for _, v := range chosen {
			fmt.Fprintf(&table, " %-10s", grid[this.Name][v.name])
		}
	}
	for _, v := range chosen {
		score := results[v.name]
		fmt.Fprintf(&table, "\n\n%s: %d/%d right, %d unanswered, mean %s",
			v.name, score.right, score.asked, score.unanswered,
			(score.latency / time.Duration(max(score.asked, 1))).Round(time.Millisecond))
		for _, miss := range score.misses {
			fmt.Fprintf(&table, "\n  - %s", miss)
		}
	}
	t.Log(table.String())
}

// judged is whether the reading is the one the case wants, and why not.
func judged(this question, result answer.Answer) (bool, string) {
	if result.Result != this.Want {
		return false, fmt.Sprintf("%s %v, wanted %s %v", result.Result, result.Keys, this.Want, this.Keys)
	}
	if this.Want != answer.Answered {
		return true, ""
	}
	for _, forbidden := range this.NotKeys {
		for _, key := range result.Keys {
			if key == forbidden {
				return false, fmt.Sprintf("chose %q, which the case rules out (%v)", forbidden, result.Keys)
			}
		}
	}
	if len(this.Keys) > 0 {
		want := map[string]bool{}
		for _, key := range this.Keys {
			want[key] = true
		}
		if len(result.Keys) != len(want) {
			return false, fmt.Sprintf("%v, wanted %v", result.Keys, this.Keys)
		}
		for _, key := range result.Keys {
			if !want[key] {
				return false, fmt.Sprintf("%v, wanted %v", result.Keys, this.Keys)
			}
		}
	}
	return true, ""
}
