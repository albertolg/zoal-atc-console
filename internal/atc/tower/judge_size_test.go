package tower_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestTheJudgeIsNotSentTheTrafficPicture(t *testing.T) {
	var prompts []string
	inner := &speaking{turns: []judgementStub{{Intent: "radio_check", Confidence: 0.95}}}
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if request.Task == contract.ModelTaskJudge {
			prompts = append(prompts, request.Prompt)
		}
		return inner.Invoke(ctx, request)
	})
	h, _ := ottawa(t, model)
	world := at("holdshort25", true)
	for i := range 40 {
		world.Tracks = append(world.Tracks, contract.Track{
			ID: fmt.Sprintf("traffic-%02d", i), Callsign: fmt.Sprintf("TFC%02d", i),
			LatitudeDeg: 45.32, LongitudeDeg: -75.66, OnGround: true,
		})
	}
	h.World(world)
	_, err := h.Pilot(context.Background(), "tower, test one two three, radio check")
	require.NoError(t, err)
	require.NotEmpty(t, prompts)
	assert.False(t, strings.Contains(prompts[0], "TFC07"), "no other aircraft in the judge prompt")
}
