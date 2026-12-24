package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The judge is told a heading and the arrival is a request only where nothing
// could be being read back and Center can put the aircraft back on (#1391).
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
