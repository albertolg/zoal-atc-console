package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The runtime marks a decision about an aircraft the console flies, and the
// model service reads it, so a real pilot's calls go first and no role has to
// know who is asking. Forgetting the mark costs an AI aircraft nothing and
// never makes a person wait, so the default has to be on the human's side.
func TestAnUnmarkedDecisionIsTreatedAsAPilots(t *testing.T) {
	assert.False(t, contract.IsForSimulated(context.Background()),
		"nothing marked is a real pilot's, and guessing the other way makes a person wait")

	marked := contract.ForSimulated(context.Background())
	assert.True(t, contract.IsForSimulated(marked))

	// The mark survives the work a call is handed to, which is what lets a role
	// pass the context it was given straight down.
	assert.True(t, contract.IsForSimulated(context.WithValue(marked, "prompt", " Toronto Centre ")),
		"a role's own values do not take the mark off")

	// And it is not something a role can put on by accident: an unrelated key
	// is not the mark.
	assert.False(t, contract.IsForSimulated(context.WithValue(context.Background(), "simulated", true)),
		"a role guessing at the mark would take a real pilot's place in the queue")
}
