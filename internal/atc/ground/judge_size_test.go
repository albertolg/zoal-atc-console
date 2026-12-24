package ground_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The judge decides what a pilot meant, and the traffic around them has no
// part in that. At CYYZ the traffic list was two thirds of this prompt and cost
// half a minute of model time per call.
func TestTheJudgeIsNotSentTheTrafficPicture(t *testing.T) {
	var prompts []string
	inner := taxiingToTwoFive()
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if request.Task == contract.ModelTaskJudge {
			prompts = append(prompts, request.Prompt)
		}
		return inner.Invoke(ctx, request)
	})
	h := complexGround(t, model)
	world := at("gate12")
	for i := range 40 {
		world.Tracks = append(world.Tracks, contract.Track{
			ID: fmt.Sprintf("traffic-%02d", i), Callsign: fmt.Sprintf("TFC%02d", i),
			LatitudeDeg: 39.001, LongitudeDeg: -104.001, OnGround: true,
		})
	}
	h.World(world)
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotEmpty(t, prompts)
	assert.False(t, strings.Contains(prompts[0], "TFC07"), "no other aircraft in the judge prompt")
}
