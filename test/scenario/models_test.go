package scenario_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func asking(task contract.ModelTask) contract.ModelRequest {
	return contract.ModelRequest{ID: "asked", Task: task, Prompt: "prompt"}
}

func TestAReadbackConsumesNoneOfTheTurnsPlanned(t *testing.T) {
	turns := []scenario.Judgement{{Intent: "taxi_request", Confidence: 0.9}}
	spoke := 0
	checked, err := scenario.ReplyInTurn(asking(contract.ModelTaskReadback), turns, &spoke, scenario.ReadbackVerdict{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"verdict":"correct","confidence":0.96}`, checked.Text, "a verdict left out is a good readback")
	assert.Zero(t, spoke)

	judged, err := scenario.ReplyInTurn(asking(contract.ModelTaskJudge), turns, &spoke, scenario.ReadbackVerdict{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"intent":"taxi_request","confidence":0.9,"slots":{}}`, judged.Text)

	_, err = scenario.ReplyInTurn(asking(contract.ModelTaskJudge), turns, &spoke, scenario.ReadbackVerdict{})
	assert.Error(t, err, "one more transmission than was planned")
}

func TestAnsweringAnswersEachTaskItsOwnWay(t *testing.T) {
	model := &scenario.Answering{
		Intent: "off_procedure", Unable: "a delay",
		Preface: []scenario.Judgement{{Intent: "check_in", Confidence: 0.9}},
	}
	for _, one := range []struct {
		task contract.ModelTask
		says string
	}{
		{contract.ModelTaskJudge, `{"intent":"check_in","confidence":0.9,"slots":{}}`},
		{contract.ModelTaskJudge, `{"intent":"off_procedure","confidence":0.95,"slots":{}}`},
		{contract.ModelTaskAnswer, `{"facts":[],"unable":"a delay","confidence":0.9}`},
	} {
		reply, err := model.Invoke(context.Background(), asking(one.task))
		require.NoError(t, err)
		assert.JSONEq(t, one.says, reply.Text)
	}
	_, err := model.Invoke(context.Background(), asking(contract.ModelTaskExplain))
	assert.Error(t, err, "no explanation was planned")
	assert.Equal(t, "prompt", model.Asked[contract.ModelTaskAnswer])
}
