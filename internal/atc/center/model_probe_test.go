//go:build model

// The Punta Cana transmissions of C90 put to the model that will hear them,
// through the real prompt, schema and parser. Behind the model tag, as
// Delivery's corpus is, because it needs a provider and its answer can change
// when nothing here did.
package center

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

func TestPuntaCanaTransmissionsAgainstTheModel(t *testing.T) {
	provider, _ := llmtest.Open(t, 3*time.Minute)
	m := New(Dependencies{Model: &liveJudge{provider}})
	off := State{IdentifiedBy: "MDCS_CTR", Arrival: "POKE2B", ViaCancelled: true}
	// The same aircraft with the arrival just given back and not read back yet.
	owing := State{IdentifiedBy: "MDCS_CTR", Arrival: "POKE2B", DescendVia: true, LastIssued: "via-1",
		ArrivalClearance: &Instruction{ID: "via-1", Heard: true, Phrase: contract.Phrase{
			Text: "Air Canada two fifty-two, proceed direct POKER, descend via the POKE two bravo arrival."}}}
	// And with a level given and read back, which it may say again.
	level := off
	level.LastIssued = "level-1"
	level.Assigned = &Assignment{ID: "level-1", AltitudeFt: 24000, Heard: true, ReadBack: true, Phrase: contract.Phrase{
		Text: "Air Canada two fifty-two, descend and maintain flight level two four zero."}}

	cases := []struct {
		state  State
		said   string
		intent intent
		fix    string
	}{
		// The two from the flight.
		{off, "Center Air Canada 252, request heading 160, back to arrival.", intentDirectRequest, ""},
		{off, "Press heading 160, continue descending via standard arrival procedure.", intentDirectRequest, ""},
		{off, "Santo Domingo Center, Air Canada 252, clear of weather, request to rejoin the STAR.", intentDirectRequest, ""},
		// What must not move.
		{off, "Center Air Canada 252, request left heading 140 due to weather.", intentWeatherDeviation, ""},
		{off, "Santo Domingo Center, Air Canada 252, request direct POKER.", intentDirectRequest, "POKER"},
		{off, "Air Canada 252, back on course.", intentOnCourse, ""},
		{off, "Air Canada 252, proceeding direct POKER.", intentOnCourse, "POKER"},
		// The garbled request again, in other words.
		{off, "Quest heading 150, resume the arrival, Air Canada 252.", intentDirectRequest, ""},
		// A readback beside it stays one (#1391).
		{owing, "Direct POKER, descend via the POKE2B arrival, Air Canada 252.", intentReadback, "POKER"},
		{owing, "Descending via the POKE2B arrival, Air Canada 252.", intentReadback, ""},
		{level, "Descend and maintain flight level 240, Air Canada 252.", intentReadback, ""},
		{off, "Descend flight level 240, Air Canada 252.", intentReadback, ""},
		{off, "Air Canada 252, request lower.", intentAltitudeRequest, ""},
	}
	for round := 0; round < 3; round++ {
		for i, c := range cases {
			input := contract.Input{
				EventID: "probe-" + string(rune('a'+i)), Kind: contract.InputPilotTranscript,
				Flight:     contract.FlightView{ID: "probe", Callsign: "ACA252"},
				Station:    contract.StationView{ID: "MDCS_CTR", Facility: "MDCS", Role: contract.RoleCenter, FrequencyHz: 124300000},
				Transcript: &contract.Transcript{Text: c.said, Confidence: 0.9, TurnID: "probe"},
			}
			heard, err := m.judge(context.Background(), c.state, uint64(round*len(cases)+i), input)
			require.NoError(t, err)
			judged := heard.primary()
			t.Logf("%-80q → %s %v", c.said, judged.Intent, judged.Slots)
			assert.Equal(t, c.intent, judged.Intent, c.said)
			if c.fix != "" {
				assert.Equal(t, c.fix, judged.Slot("fix"), c.said)
			}
		}
	}
}

// liveJudge is the provider as this controller sees it, without the model
// service's cache, as Delivery's corpus does it.
type liveJudge struct{ provider llm.Backend }

func (j *liveJudge) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	result, err := j.provider.Generate(ctx, request.Task, request.Prompt)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: result.Text,
		Provider: j.provider.Name(), Model: result.Model, CompletedAt: time.Now().UTC(),
	}, nil
}
