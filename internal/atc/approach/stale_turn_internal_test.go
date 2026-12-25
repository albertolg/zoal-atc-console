package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a simulated Los Angeles a turn onto final was said a minute after it was decided.
// The aircraft had flown away from the field meanwhile, and joined beside another.
func TestATurnOntoFinalIsNotSaidHalfAMinuteLate(t *testing.T) {
	cleared, err := contract.Event(eventApproachCleared, approachCleared{Clearance: Clearance{ID: "turn", Runway: "24R"}})
	require.NoError(t, err)
	outcome := contract.Outcome{
		Events:       []contract.DomainEvent{cleared},
		Transmission: &contract.Transmission{ID: "turn", Category: contract.CategoryClearance},
	}

	life, instructs := lifeOf(State{Vectoring: &Vectoring{Runway: "24R"}}, outcome)
	assert.True(t, instructs)
	assert.LessOrEqual(t, life, 30*time.Second)
	assert.Positive(t, life)

	life, _ = lifeOf(State{}, outcome)
	assert.Zero(t, life, "a clearance with no turn in it is true wherever the aircraft is")
}
