package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Tower and Departure on one channel both hear a departure that has been sent
// on, and only Departure warns it of the ground.
func TestOnlyOnePositionOnAChannelWarnsOfTheGround(t *testing.T) {
	input := contract.Input{Station: contract.StationView{FrequencyHz: 118_800_000}}
	assert.True(t, handedOnHere(State{HandedTo: "departure", HandedToHz: 118_800_000}, input))
	assert.False(t, handedOnHere(State{HandedTo: "departure", HandedToHz: 128_175_000}, input), "still here, and nobody else hears it")
	assert.False(t, handedOnHere(State{HandedTo: "departure"}, input), "sent on with no frequency")
	assert.False(t, handedOnHere(State{}, input))
}
