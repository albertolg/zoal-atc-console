package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func readingTurns(path string) []contract.ModelResponse {
	return []contract.ModelResponse{toolCall("read_dataref", map[string]any{"path": path}), {}}
}

// askedTheAircraft runs the question to the point the open tier asks the
// aircraft to read a dataref.
func askedTheAircraft(t *testing.T, model *unplacedModel) (*scenario.Harness, contract.AircraftQuery, atcruntime.Result) {
	t.Helper()
	h := phoningOpen(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, what vertical speed do you see us selected for?")
	require.NoError(t, err)
	asked, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	require.Nil(t, asked.Transmission)
	require.Len(t, asked.Queries, 1, asked.NoActionReason)
	require.Len(t, asked.Timers, 1, "a timer gives up on the aircraft")
	return h, asked.Queries[0], asked
}

// Anything the simulator holds about the aircraft that telemetry does not carry
// is read from it: the query goes out, the reading comes back, and the sentence
// is checked against it.
func TestTheOpenTierReadsADatarefFromTheAircraft(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "selected vertical speed", explain: "look_it_up",
		lookup: readingTurns("sim/cockpit2/autopilot/vvi_dial_fpm")}
	var heard string
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		heard = messages[len(messages)-1].Content
		return contract.ModelResponse{Text: `{"say":"I show 1500 feet per minute selected.","confidence":0.9}`}
	}
	h, query, _ := askedTheAircraft(t, model)
	assert.Equal(t, []string{"sim/cockpit2/autopilot/vvi_dial_fpm"}, query.Datarefs)

	read, err := h.Reading(context.Background(), contract.AircraftReading{ID: query.ID,
		Values: map[string]float64{"sim/cockpit2/autopilot/vvi_dial_fpm": 1500}})
	require.NoError(t, err)
	assert.Equal(t, "sim/cockpit2/autopilot/vvi_dial_fpm = 1500", heard)
	require.Len(t, read.Timers, 1)
	said, err := h.Fire(context.Background(), read.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "I show one thousand five hundred feet per minute selected.")
}

// A reading for a query this position is not waiting on is not said.
func TestAStaleReadingIsNotSaid(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "selected vertical speed", explain: "look_it_up",
		lookup: readingTurns("sim/cockpit2/autopilot/vvi_dial_fpm")}
	h, _, _ := askedTheAircraft(t, model)
	stale, err := h.Reading(context.Background(), contract.AircraftReading{ID: "someone-else",
		Values: map[string]float64{"sim/cockpit2/autopilot/vvi_dial_fpm": 1500}})
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission)
	assert.Equal(t, "center_reading_not_awaited", stale.NoActionReason)
}

// A path that is not a dataref never reaches the aircraft, and the conversation
// is told at once that there was no answer.
func TestAPathThatIsNoDatarefIsNeverSent(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "selected vertical speed", explain: "look_it_up",
		lookup: readingTurns("rm -rf /")}
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		assert.Equal(t, "no answer", messages[len(messages)-1].Content)
		return contract.ModelResponse{Text: `{"say":"","confidence":0.9}`}
	}
	h := phoningOpen(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, what vertical speed do you see us selected for?")
	require.NoError(t, err)
	prepared, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	assert.Empty(t, prepared.Queries)
	require.Len(t, prepared.Timers, 1)
	said, err := h.Fire(context.Background(), prepared.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "no information on that")
}
