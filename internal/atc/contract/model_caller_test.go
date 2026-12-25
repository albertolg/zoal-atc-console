package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The runtime marks a decision about an aircraft the console flies, so that the
// model service can put real pilots' calls first. An unmarked call is treated
// as a real pilot's, so that a forgotten mark never makes a person wait.
func TestAnUnmarkedDecisionIsTreatedAsAPilots(t *testing.T) {
	assert.False(t, contract.IsForSimulated(context.Background()),
		"nothing marked is a real pilot's, and guessing the other way makes a person wait")

	marked := contract.ForSimulated(context.Background())
	assert.True(t, contract.IsForSimulated(marked))

	// The mark survives a derived context.
	assert.True(t, contract.IsForSimulated(context.WithValue(marked, "prompt", " Toronto Centre ")),
		"a role's own values do not take the mark off")

	// An unrelated context key is not the mark.
	assert.False(t, contract.IsForSimulated(context.WithValue(context.Background(), "simulated", true)),
		"a role guessing at the mark would take a real pilot's place in the queue")
}
