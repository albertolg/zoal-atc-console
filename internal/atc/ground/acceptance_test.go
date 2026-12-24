//go:build model

package ground_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Ground's real-model suite is deliberately outside the hermetic ordinary
// gate. Running it is an explicit request to test the configured model, so an
// unavailable provider is a failure rather than a skip.
const groundAcceptanceRepeats = 2

// logUnread says so when Ground could not read the model's judgement of a turn.
func logUnread(t *testing.T, judge *llmtest.Judge, turn string, result atcruntime.Result) {
	t.Helper()
	if issue := llmtest.JudgementIssue(result.Events, "ground.pilot_turn_observed"); issue != "" {
		t.Logf("%s could not be read: %s\n  provider: %q", turn, issue, judge.Last())
	}
}

func groundHeard(t *testing.T, judge *llmtest.Judge, said groundUtterance) (ground.State, string) {
	t.Helper()
	h := complexGround(t, judge)
	if said.Callsign != "" {
		h.Flight(contract.FlightView{
			ID: "flight-1", Callsign: said.Callsign, ActiveFrequencyHz: groundChannel,
		})
	}
	h.World(at("gate12"))
	if said.Opening != "" {
		opened, err := h.Pilot(context.Background(), said.Opening)
		require.NoError(t, err)
		logUnread(t, judge, fmt.Sprintf("%q opening", said.Name), opened)
		state := groundState(t, h)
		require.Equal(t, "taxi_request", state.LastIntent,
			"%q needs a taxi request before its tested turn; provider: %q", said.Name, judge.Last())
		require.NotNil(t, state.Taxi,
			"%q needs an issued taxi instruction before its tested turn; provider: %q", said.Name, judge.Last())
	}
	if said.PendingTaxi != "" {
		pendingResult, err := h.Pilot(context.Background(), said.PendingTaxi)
		require.NoError(t, err)
		logUnread(t, judge, fmt.Sprintf("%q pending request", said.Name), pendingResult)
		state := groundState(t, h)
		require.Equal(t, "taxi_request", state.LastIntent,
			"%q needs an incomplete taxi request before its tested turn; provider: %q", said.Name, judge.Last())
		require.Nil(t, state.Taxi,
			"%q setup unexpectedly issued taxi; provider: %q", said.Name, judge.Last())
		require.NotNil(t, state.TaxiConversation,
			"%q setup did not retain its open taxi request; provider: %q", said.Name, judge.Last())
	}
	if said.Where != "" {
		h.World(at(said.Where))
	}
	if said.Crossing != "" {
		requested, err := h.Pilot(context.Background(),
			"Test one two three, request crossing Runway "+said.Crossing)
		require.NoError(t, err)
		logUnread(t, judge, fmt.Sprintf("%q crossing request", said.Name), requested)
		state := groundState(t, h)
		require.Equal(t, "crossing_request", state.LastIntent,
			"%q needs a crossing request before its tested turn; provider: %q", said.Name, judge.Last())
		require.Equal(t, said.Crossing, state.OfferedToTower,
			"the aircraft is offered to the position that owns the pavement")
		// Tower takes it and puts them across on its own frequency, so what
		// comes back here is the aeroplane with the runway behind it.
		sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", said.Crossing))
		require.NoError(t, err)
		require.NotNil(t, sent.Transmission)
		back, err := h.Coordination(context.Background(), *towerSays("tower.handoff", said.Crossing))
		require.NoError(t, err)
		require.NotNil(t, back.Transmission)
	}

	result, err := h.Pilot(context.Background(), said.Says)
	require.NoError(t, err)
	logUnread(t, judge, fmt.Sprintf("%q", said.Name), result)
	spoken := ""
	if result.Transmission != nil {
		spoken = result.Transmission.Text
	}
	return groundState(t, h), spoken
}

func TestConfiguredModelHearsCurrentGroundCorpus(t *testing.T) {
	judge, name := llmtest.OpenJudge(t, 3*time.Minute)

	t.Logf("corpus %s, prompt %s, model %s, temperature 0 seed 1234, %d passes",
		CorpusVersion, ground.JudgePromptVersion(), name, groundAcceptanceRepeats)

	type decision struct {
		intent    string
		also      string
		emergency bool
		spoken    string
	}
	first := map[string]decision{}
	misheard := 0
	for pass := 1; pass <= groundAcceptanceRepeats; pass++ {
		for _, said := range groundCorpus {
			said := said
			t.Run(fmt.Sprintf("pass %d/%s", pass, said.Name), func(t *testing.T) {
				state, spoken := groundHeard(t, judge, said)
				if state.LastIntent != said.Want {
					misheard++
					t.Errorf("heard %q as %s, wanted %s\n  words: %q\n  provider: %q\n  answered: %q",
						said.Name, state.LastIntent, said.Want, said.Says, judge.Last(), spoken)
					return
				}
				for _, wanted := range said.Also {
					assert.Contains(t, state.AlsoHeard, wanted,
						"%q also said %s, but Ground did not record it; provider: %q",
						said.Name, wanted, judge.Last())
				}
				assert.Equal(t, said.Emergency, state.Emergency,
					"%q reached the intent but not the emergency overlay; provider: %q",
					said.Name, judge.Last())
				if said.Silent {
					assert.Empty(t, spoken, "%q should close the exchange without transmitting", said.Name)
				} else {
					assert.NotEmpty(t, spoken, "%q was answered with silence", said.Name)
				}
				if said.Answer != "" {
					assert.Contains(t, spoken, said.Answer,
						"%q reached the intent but not its grounded policy outcome; provider: %q",
						said.Name, judge.Last())
				}
				current := decision{
					intent: state.LastIntent, also: strings.Join(state.AlsoHeard, ","),
					emergency: state.Emergency, spoken: spoken,
				}
				if pass == 1 {
					first[said.Name] = current
					return
				}
				assert.Equal(t, first[said.Name], current,
					"temperature-zero seeded judgement changed between acceptance passes")
			})
		}
	}

	t.Logf("%s, %s each on average, %d misheard", judge.Spent(), judge.Average(), misheard)
}
