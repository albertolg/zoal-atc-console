package center

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "Unable" is only half an answer. A request Center holds nothing for is
// answered with the next step the pilot can take, and each of those steps is a
// sentence this position writes (docs/development/shared-questions.md).

// Every step the pilot can be sent to is said, and one with nothing behind it
// — an ATIS the destination does not publish — says nothing rather than a
// sentence pointing at nothing.
func TestEveryNextStepIsSaid(t *testing.T) {
	input := contract.Input{Station: contract.StationView{Country: "USA"}}
	m := displays(nil, nil)

	assert.Equal(t, "unable, say the level you are requesting.",
		said(m.instead(context.Background(), input, insteadLevel)))
	assert.Equal(t, "unable, say the fix you are requesting direct.",
		said(m.instead(context.Background(), input, insteadDirect)))
	assert.Equal(t, "unable, say the deviation you need, left or right of course.",
		said(m.instead(context.Background(), input, insteadDeviation)))
	assert.Equal(t, "unable, Approach will have that after your handoff.",
		said(m.instead(context.Background(), input, insteadApproach)))

	assert.Empty(t, said(m.instead(context.Background(), input, insteadNobody)),
		"nobody having it is said by heldElsewhere, not here")
	assert.Empty(t, said(m.instead(context.Background(), input, "not_a_step")))
}

// Where the request is the destination's weather and the field publishes an
// ATIS, the pilot is sent to it with its channel rather than left with "unable".
func TestWithoutWeatherThePilotIsSentToTheATIS(t *testing.T) {
	input := overOttawa()
	input.Station = contract.StationView{Country: "CAN"}
	input.Flight.ID = "flight-1"

	m := displays(nil, &contract.Broadcast{Facility: "CYOW", FrequencyHz: 121_150_000})
	m.plans = contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Destination: "CYOW"}, true, nil
	})
	assert.Equal(t, "unable, I have no weather for Ottawa, the ATIS is on one two one point one five.",
		said(m.instead(context.Background(), input, insteadATIS)))

	// A destination publishing no ATIS is never sent to one.
	assert.Empty(t, said(displays(nil, nil).instead(context.Background(), input, insteadATIS)))
}
