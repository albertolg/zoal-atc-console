package scenario

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// AskEveryQuestion presses every question the menu offers and requires each
// answered at once, from the position's own sheet: an advisory, never "stand
// by", and on a console with no model.
func AskEveryQuestion(t testing.TB, h *Harness) {
	t.Helper()
	ctx := context.Background()
	keys := h.Questions(ctx)
	require.NotEmpty(t, keys, "the position offers questions about what it holds")
	for _, key := range keys {
		result, err := h.Press(ctx, key)
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, key)
		assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category, key)
		assert.NotContains(t, strings.ToLower(result.Transmission.Text), "stand by", key)
		assert.NotContains(t, strings.ToLower(result.Transmission.Text), "say again", key)
	}
}
