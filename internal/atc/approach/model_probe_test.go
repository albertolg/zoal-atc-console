//go:build model

// Vector requests, localizer reports, a frequency change and a readback, put to
// the model that will hear them, through the real prompt, schema and parser.
// Behind the model tag, as Delivery's corpus is, because it needs a provider
// and its answer can change when nothing here did.
package approach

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

func TestMiamiTransmissionsAgainstTheModel(t *testing.T) {
	provider, _ := llmtest.Open(t, 3*time.Minute)
	m := New(Dependencies{Model: &liveJudge{provider}})
	state := State{Identified: true, Runway: "09", Vectoring: &Vectoring{Runway: "09", Ident: "I09", Visual: true}}

	cases := []struct {
		said        string
		intent      intent
		established bool
	}{
		{"Miami Approach, Air Canada 255, I was expecting a vector to the final fix.", intentApproachRequest, false},
		{"Miami Approach Air Canada 255, request vector to final.", intentApproachRequest, false},
		{"Miami Approach, Air Canada 255, Estabration Localizer.", intentApproachRequest, true},
		{"Miami Approach Air Canada 255, Established, ILS, runway 09.", intentApproachRequest, true},
		{"- Request frequency change to Miami Tower.", intentFrequencyChange, false},
		{"Request vectors to final runway 09, Air Canada 255.", intentApproachRequest, false},
		{"Turn right heading 245, Air Canada 255.", intentReadback, false},
	}
	for round := 0; round < 2; round++ {
		for i, c := range cases {
			input := contract.Input{
				EventID: "probe-" + string(rune('a'+i)), Kind: contract.InputPilotTranscript,
				Flight:     contract.FlightView{ID: "probe", Callsign: "ACA255"},
				Station:    contract.StationView{ID: "KMIA_APP", Facility: "KMIA", Role: contract.RoleApproach, FrequencyHz: 120500000},
				Transcript: &contract.Transcript{Text: c.said, Confidence: 0.9, TurnID: "probe"},
			}
			heard, err := m.judge(context.Background(), state, uint64(round*10+i), input)
			require.NoError(t, err)
			judged := heard.primary()
			t.Logf("%-70q → %s %v", c.said, judged.Intent, judged.Slots)
			assert.Equal(t, c.intent, judged.Intent, c.said)
			if c.established {
				assert.Equal(t, "yes", judged.Slot("established"), c.said)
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
