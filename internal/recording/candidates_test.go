package recording_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/recording"
)

func lookedUp(t *testing.T, at time.Time, said string, sentence string, tool string, args map[string]string) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"said": said,
		"open": map[string]any{"sentence": sentence, "refused": map[bool]string{true: "", false: "nothing_found"}[sentence != ""],
			"grounds": []map[string]any{{"tool": tool, "args": args, "found": sentence != ""}}},
	})
	require.NoError(t, err)
	outcome := atcruntime.OutcomeEvent{Role: contract.RoleCenter, FlightID: "7a90cf", StationID: "KZBW_CTR",
		Outcome: contract.Outcome{NoActionReason: "said", Events: []contract.DomainEvent{
			{Kind: "center.question_retired", Payload: json.RawMessage(`{}`)},
			{Kind: "center.question_looked_up", Payload: payload},
		}}}
	envelope, err := event.New("out-"+said, event.TypeControllerOutcome, at, outcome)
	require.NoError(t, err)
	line, err := json.Marshal(envelope)
	require.NoError(t, err)
	return append(line, '\n')
}

// The questions the open tier handled come back out of the recordings,
// grouped by the tools that answered them, the most asked first.
func TestCandidatesAreTheOpenTiersQuestionsGroupedByTool(t *testing.T) {
	dir := t.TempDir()
	session := filepath.Join(dir, "2026-11-17-220812-7a90cf")
	require.NoError(t, os.MkdirAll(session, 0o755))
	at := time.Date(2026, 11, 17, 22, 30, 0, 0, time.UTC)
	var lines []byte
	lines = append(lines, lookedUp(t, at, "how long is the runway at Boston", "The longest runway is 10080 feet long.",
		"airport", map[string]string{"icao": "KBOS"})...)
	lines = append(lines, lookedUp(t, at.Add(time.Minute), "and Ottawa's longest", "Ottawa's longest is 10000 feet.",
		"airport", map[string]string{"icao": "CYOW"})...)
	lines = append(lines, lookedUp(t, at.Add(2*time.Minute), "any NOTAMs for Ottawa", "", "weather", map[string]string{"icao": "CYOW"})...)
	require.NoError(t, os.WriteFile(filepath.Join(session, "outcomes.console-1.jsonl"), lines, 0o644))
	// Not a session directory, so not read.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644))

	candidates, err := recording.Candidates(dir)
	require.NoError(t, err)
	require.Len(t, candidates, 3)
	assert.Equal(t, "how long is the runway at Boston", candidates[0].Said)
	assert.Equal(t, []string{"airport(icao=KBOS)"}, candidates[0].Tools)
	assert.True(t, candidates[0].Answered())
	assert.False(t, candidates[2].Answered())

	report := recording.Report(candidates)
	assert.Contains(t, report, "3 questions reached the open tier, 2 answered, 1 refused.")
	assert.Contains(t, report, "airport — asked 2 times")
	assert.Less(t, indexOf(report, "airport — asked 2 times"), indexOf(report, "weather — asked 1 times"), "most asked first")
	assert.Contains(t, report, `said: "The longest runway is 10080 feet long."`)
	assert.Contains(t, report, "called: weather(icao=CYOW) found nothing")
	assert.Contains(t, report, "refused: nothing_found")
}

func TestOutcomesAreRecordedAndNeverReplayed(t *testing.T) {
	for _, role := range contract.Roles {
		assert.Equal(t, "outcomes", recording.Recorded[atcruntime.ControllerOutcomeStream(role)], role)
	}
}

func indexOf(text, part string) int {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return i
		}
	}
	return -1
}
