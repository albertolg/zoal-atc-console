//go:build compare

package llm

// make compare-models puts twenty prompts this console actually sent — taken
// from the DEBUG log of real flights, each with the answer it should have had
// — to every model named, through the same transport and per-task decoding
// production uses, and says how often each was right and how long it took.
// codex/<model> and copilot/<model> name a model behind a CLI, and the bare
// "codex" or "copilot" the one that CLI defaults to; any other name is Ollama's.
//
// It is a measurement and not a gate: it fails only when it cannot ask at all.
// A call that runs past the deadline production would give it counts as wrong,
// because to the pilot it was.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"text/tabwriter"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type compareCase struct {
	Name       string        `json:"name"`
	Role       string        `json:"role"`
	Task       string        `json:"task"`
	RequestID  string        `json:"request_id"`
	LoggedAt   string        `json:"logged_at"`
	Transcript string        `json:"transcript"`
	Expect     compareExpect `json:"expect"`
	Reference  struct {
		Model     string `json:"model"`
		LatencyMS int64  `json:"latency_ms"`
	} `json:"reference"`
	Prompt string `json:"prompt"`
}

// compareExpect is the answer a case should get. Only the fields its task
// reads are set; a slot is checked only when it is named here.
type compareExpect struct {
	Intent      string            `json:"intent,omitempty"`
	Slots       map[string]string `json:"slots,omitempty"`
	Verdict     string            `json:"verdict,omitempty"`
	Element     string            `json:"element,omitempty"`
	FrequencyHz int64             `json:"frequency_hz,omitempty"`
	Facts       []string          `json:"facts,omitempty"`
	// None is the honest no-answer: a reply below the gate is what was wanted.
	None bool `json:"none,omitempty"`
}

// The gates each task's caller applies; below one the console treats the
// reply as no answer at all (say again, or no split).
var compareGates = map[string]float64{
	"judge": 0.65, "answer": 0.65, "readback": 0.7, "sector": 0.7,
}

type compareResult struct {
	Model   string        `json:"model"`
	Case    string        `json:"case"`
	Task    string        `json:"task"`
	Run     int           `json:"run"`
	Correct bool          `json:"correct"`
	Why     string        `json:"why,omitempty"`
	Latency time.Duration `json:"latency_ns"`
	Got     string        `json:"got"`
	Error   string        `json:"error,omitempty"`
}

func TestCompareModels(t *testing.T) {
	url := envOr("ZOAL_ATC_LLM_URL", "http://127.0.0.1:11434")
	models := splitList(os.Getenv("COMPARE_MODELS"))
	if len(models) == 0 {
		models = splitList(os.Getenv("ZOAL_ATC_LLM_MODEL"))
	}
	if len(models) == 0 {
		t.Fatal("name the models: make compare-models MODELS=qwen4:35b-a3b-q4_K_M,qwen3:14b")
	}
	repeat := 1
	if raw := os.Getenv("COMPARE_REPEAT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("COMPARE_REPEAT=%q: want a positive integer", raw)
		}
		repeat = n
	}
	quick := envDuration(t, "ZOAL_ATC_LLM_JUDGE_TIMEOUT", DefaultQuickTimeout)
	long := envDuration(t, "ZOAL_ATC_LLM_TIMEOUT", 6*time.Minute)
	cases := loadCompareCases(t)
	if only := splitList(os.Getenv("COMPARE_CASES")); len(only) > 0 {
		cases = slices.DeleteFunc(cases, func(c compareCase) bool {
			return !slices.ContainsFunc(only, func(s string) bool { return strings.Contains(c.Name, s) })
		})
	}

	var all []compareResult
	warm := map[string]time.Duration{}
	failedWarm := map[string]string{}
	for _, name := range models {
		t.Logf("── %s: warming", name)
		ctx, cancel := context.WithTimeout(context.Background(), long)
		started := time.Now()
		provider, err := Open(ctx, compareBackend(name, url))
		cancel()
		if err != nil {
			t.Logf("   %s skipped: %v", name, err)
			failedWarm[name] = err.Error()
			continue
		}
		warm[name] = time.Since(started)
		for run := 1; run <= repeat; run++ {
			for _, c := range cases {
				r := askCompare(provider, name, c, run, quick, long)
				all = append(all, r)
				mark := "ok  "
				if !r.Correct {
					mark = "MISS"
				}
				t.Logf("   %s %-32s %6.1fs  %s", mark, c.Name, r.Latency.Seconds(), describe(r))
			}
		}
	}
	if len(warm) == 0 {
		t.Fatalf("no model could be asked: %v", failedWarm)
	}
	report := compareReport(models, cases, all, warm, failedWarm, repeat)
	fmt.Println(report)
	if out := os.Getenv("COMPARE_OUT"); out != "" {
		data, _ := json.MarshalIndent(all, "", " ")
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Errorf("write %s: %v", out, err)
		} else {
			t.Logf("every answer written to %s", out)
		}
	}
}

// compareBackend reads a name from MODELS.
func compareBackend(name, url string) BackendConfig {
	provider, model, _ := strings.Cut(name, "/")
	if provider == ProviderCodex || provider == ProviderCopilot {
		return BackendConfig{Provider: provider, Model: model}
	}
	return BackendConfig{URL: url, Model: name}
}

func askCompare(p Backend, name string, c compareCase, run int, quick, long time.Duration) compareResult {
	deadline := quick
	if c.Task == string(contract.ModelTaskAnswer) {
		deadline = long
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	started := time.Now()
	res, err := p.Generate(ctx, contract.ModelTask(c.Task), c.Prompt)
	r := compareResult{Model: name, Case: c.Name, Task: c.Task, Run: run, Latency: time.Since(started)}
	if err != nil {
		r.Error = err.Error()
		r.Why = "provider failed"
		if ctx.Err() != nil {
			r.Why = fmt.Sprintf("past the %s production deadline", deadline)
		}
		return r
	}
	r.Got = strings.TrimSpace(res.Text)
	r.Correct, r.Why = scoreCompare(c, r.Got)
	return r
}

// scoreCompare reads the reply the way its caller would — the first JSON
// object in the text, fences and all, gated on its confidence — and checks it
// against what the case expects.
func scoreCompare(c compareCase, text string) (bool, string) {
	reply, err := firstObject(text)
	if err != nil {
		return false, "unparseable: " + err.Error()
	}
	confidence, _ := number(reply["confidence"])
	gated := confidence < compareGates[c.Task]
	want := c.Expect
	if want.None {
		if gated {
			return true, ""
		}
		return false, fmt.Sprintf("answered at %.2f where the names say nothing", confidence)
	}
	if gated {
		return false, fmt.Sprintf("below the %.2f gate (%.2f)", compareGates[c.Task], confidence)
	}
	switch c.Task {
	case "judge":
		if got := str(reply["intent"]); got != want.Intent {
			return false, fmt.Sprintf("intent %q, want %q", got, want.Intent)
		}
		slots, _ := reply["slots"].(map[string]any)
		for key, value := range want.Slots {
			if got := str(slots[key]); normal(got) != normal(value) {
				return false, fmt.Sprintf("slot %s=%q, want %q", key, got, value)
			}
		}
	case "readback":
		if got := str(reply["verdict"]); got != want.Verdict {
			return false, fmt.Sprintf("verdict %q, want %q", got, want.Verdict)
		}
		if want.Element != "" {
			if got := str(reply["element"]); got != want.Element {
				return false, fmt.Sprintf("element %q, want %q", got, want.Element)
			}
		}
	case "sector":
		if got, _ := number(reply["frequency_hz"]); int64(got) != want.FrequencyHz {
			return false, fmt.Sprintf("frequency_hz %.0f, want %d", got, want.FrequencyHz)
		}
	case "answer":
		var got []string
		if facts, ok := reply["facts"].([]any); ok {
			for _, f := range facts {
				got = append(got, str(f))
			}
		}
		sort.Strings(got)
		expected := slices.Clone(want.Facts)
		sort.Strings(expected)
		if !slices.Equal(got, expected) {
			return false, fmt.Sprintf("facts %v, want %v", got, expected)
		}
	default:
		return false, "no scorer for task " + c.Task
	}
	return true, ""
}

func compareReport(models []string, cases []compareCase, all []compareResult,
	warm map[string]time.Duration, failedWarm map[string]string, repeat int) string {
	tasks := []string{}
	for _, c := range cases {
		if !slices.Contains(tasks, c.Task) {
			tasks = append(tasks, c.Task)
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "\n%d real prompts × %d run(s)\n\n", len(cases), repeat)
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', tabwriter.AlignRight)
	header := "model\tcorrect\t"
	for _, task := range tasks {
		header += task + "\t"
	}
	header += "failed\tmean\tp50\tp95\tmax\twarm\t"
	fmt.Fprintln(w, header)
	for _, name := range models {
		if reason, ok := failedWarm[name]; ok {
			fmt.Fprintf(w, "%s\tnot run: %s\t\n", name, firstLine(reason))
			continue
		}
		var mine []compareResult
		for _, r := range all {
			if r.Model == name {
				mine = append(mine, r)
			}
		}
		row := fmt.Sprintf("%s\t%s\t", name, fraction(mine, ""))
		for _, task := range tasks {
			row += fraction(mine, task) + "\t"
		}
		var latencies []time.Duration
		failed := 0
		for _, r := range mine {
			latencies = append(latencies, r.Latency)
			if r.Error != "" {
				failed++
			}
		}
		slices.Sort(latencies)
		row += fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%s\t", failed, secs(mean(latencies)),
			secs(percentile(latencies, 50)), secs(percentile(latencies, 95)),
			secs(latencies[len(latencies)-1]), secs(warm[name]))
		fmt.Fprintln(w, row)
	}
	w.Flush()
	fmt.Fprintf(&b, "\nfailed: provider errors and calls past the production deadline (judge, readback and sector %s; answer %s)\n",
		envOr("ZOAL_ATC_LLM_JUDGE_TIMEOUT", DefaultQuickTimeout.String()), envOr("ZOAL_ATC_LLM_TIMEOUT", "6m"))

	// The misses, case by case, so a score can be argued with.
	fmt.Fprintln(&b, "\nmisses:")
	missed := false
	for _, r := range all {
		if !r.Correct {
			missed = true
			fmt.Fprintf(&b, "  %-22s %-32s %s\n", r.Model, r.Case, describe(r))
		}
	}
	if !missed {
		fmt.Fprintln(&b, "  none")
	}
	return b.String()
}

func describe(r compareResult) string {
	if r.Correct {
		return oneLine(r.Got, 90)
	}
	if r.Error != "" {
		return r.Why + ": " + oneLine(r.Error, 80)
	}
	return r.Why + " — " + oneLine(r.Got, 70)
}

func loadCompareCases(t *testing.T) []compareCase {
	t.Helper()
	data, err := os.ReadFile("testdata/compare-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []compareCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("compare cases: %v", err)
	}
	for _, c := range cases {
		if _, ok := compareGates[c.Task]; !ok {
			t.Fatalf("case %s: task %q has no scorer", c.Name, c.Task)
		}
	}
	return cases
}

func firstObject(text string) (map[string]any, error) {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return nil, fmt.Errorf("no JSON object")
	}
	decoder := json.NewDecoder(strings.NewReader(text[start:]))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	return object, nil
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// normal compares slot values the way a reader would: case, spacing and the
// thousands separator are not the value.
func normal(s string) string {
	return strings.NewReplacer(" ", "", ",", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(s)))
}

func fraction(results []compareResult, task string) string {
	right, total := 0, 0
	for _, r := range results {
		if task != "" && r.Task != task {
			continue
		}
		total++
		if r.Correct {
			right++
		}
	}
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d", right, total)
}

func mean(ds []time.Duration) time.Duration {
	var sum time.Duration
	for _, d := range ds {
		sum += d
	}
	return sum / time.Duration(max(len(ds), 1))
}

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := (len(sorted)*p + 99) / 100
	return sorted[min(max(i-1, 0), len(sorted)-1)]
}

func secs(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func firstLine(s string) string { return oneLine(s, 80) }

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envDuration(t *testing.T, key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("%s=%q: %v", key, raw, err)
	}
	return d
}
