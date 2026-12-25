package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The judge is told that a heading or the arrival is a request only where no
// readback is owed and Center can put the aircraft back on the arrival.
func TestTheJudgeIsToldAnAircraftIsOffItsArrivalOnlyWhenItOwesNoReadback(t *testing.T) {
	given := &Instruction{ID: "direct-1", Text: "proceed direct POKER"}
	read := *given
	read.ReadBack = true

	assert.NotEmpty(t, offArrivalNote(State{ViaCancelled: true}))
	assert.NotEmpty(t, offArrivalNote(State{ViaCancelled: true, DirectClearance: &read, LastIssued: read.ID}))
	assert.Empty(t, offArrivalNote(State{ViaCancelled: true, DirectClearance: given, LastIssued: given.ID}),
		"a direct is waiting to be read back")
	assert.Empty(t, offArrivalNote(State{DescendVia: true}), "on its arrival")
	assert.Empty(t, offArrivalNote(State{}))
}
