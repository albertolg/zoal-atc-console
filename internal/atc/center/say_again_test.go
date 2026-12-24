package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Vancouver, "repeat last transmission please" straight after the handoff
// was stood by and sent to the answering model. A controller says it again.
func TestAPilotAskingForTheLastTransmissionHearsItAgain(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "say_again", Confidence: 0.92},
	}}
	h := intoVancouverHearing(t, model, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7",
		vancouver, eastOfBooth(80, 440))
	require.NotNil(t, observed(t, h, eastOfBooth(80, 440)), "descend via")

	handoff, err := h.Advance(flown).World(eastOfBooth(-5, 300)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handoff.Transmission)
	require.Contains(t, handoff.Transmission.Text, "contact")

	again, err := h.Pilot(context.Background(), "Vancouver centre, test one two three, repeat last transmission please")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, handoff.Transmission.Text, again.Transmission.Text)
	assert.Equal(t, handoff.Transmission.Category, again.Transmission.Category)
}

// An instruction said again is still an instruction, and still wants its
// readback.
func TestAnInstructionSaidAgainIsStillOne(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "say_again", Confidence: 0.92},
	}}
	h := intoVancouverHearing(t, model, "26L", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7",
		vancouver, eastOfBooth(80, 440))
	cleared := observed(t, h, eastOfBooth(80, 440))
	require.NotNil(t, cleared)
	require.Contains(t, cleared.Text, "descend via")

	again, err := h.Pilot(context.Background(), "say again")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, cleared.Text, again.Transmission.Text)
	assert.Equal(t, contract.CategoryClearance, again.Transmission.Category)
	assert.True(t, again.Transmission.RequiresReadback)
}
