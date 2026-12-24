package scenario

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// Twice executes one input two times over, which is a stream delivering it again,
// and answers what the controller did with each.
func (h *Harness) Twice(ctx context.Context, input contract.Input) (first, second atcruntime.Result, err error) {
	if first, err = h.Execute(ctx, input); err != nil {
		return first, second, err
	}
	second, err = h.Execute(ctx, input)
	return first, second, err
}

// AssertRepeated checks the second delivery of one input (Twice): known for a
// duplicate, said in the first one's words, and nothing decided again.
func AssertRepeated(t testing.TB, first, second atcruntime.Result) {
	t.Helper()
	assert.True(t, second.Duplicate)
	assert.Equal(t, uint64(1), second.StateVersion)
	said := second.DeliverableOutcome().Transmission
	require.NotNil(t, said)
	assert.Equal(t, first.Transmission.ID, said.ID)
	assert.Equal(t, first.Transmission.Text, said.Text)
}
