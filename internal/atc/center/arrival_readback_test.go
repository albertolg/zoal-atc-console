package center_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// checksWhatWasSaid judges a planned sequence of turns, and answers the
// readback check by what it was asked about: a readback is correct only when it
// is checked against the instruction the pilot is repeating.
type checksWhatWasSaid struct {
	turns   []judgementStub
	spoke   int
	repeats string
}

func (c *checksWhatWasSaid) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	var body any
	if request.Task == contract.ModelTaskReadback {
		_, facts, _ := strings.Cut(request.Prompt, "The instruction and the reply:")
		if strings.Contains(facts, c.repeats) {
			body = readBackCorrectly()
		} else {
			body = readBackWrongly("altitude", "33000", "")
		}
	} else {
		turn := c.turns[c.spoke]
		c.spoke++
		if turn.Slots == nil {
			turn.Slots = map[string]string{}
		}
		body = turn
	}
	return scenario.Reply(request, "checks", body)
}

// "Cleared via the HABBS seven arrival" read back was checked against flight
// level three three zero — a climb given and read back half an hour before —
// and answered "negative, climb and maintain flight level three three zero",
// twice. The arrival is an instruction of its own.
func TestTheArrivalReadbackIsCheckedAgainstTheArrival(t *testing.T) {
	model := &checksWhatWasSaid{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95},
	}}
	h := checkedIn(t, model, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(200, 34000), published())

	cleared, err := h.World(near(100, 34000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "TICAT one arrival")

	model.repeats = "TICAT one arrival"
	read, err := h.Pilot(context.Background(), "cleared via the TICAT one arrival, test one two three")
	require.NoError(t, err)
	assert.Nil(t, read.Transmission, "a correct readback of the arrival is not answered 'negative'")
	assert.Equal(t, "center_readback_correct", read.NoActionReason)
	state := centerState(t, h)
	require.NotNil(t, state.ArrivalClearance)
	assert.True(t, state.ArrivalClearance.ReadBack)

	again, err := h.Pilot(context.Background(), "cleared via the TICAT one, test one two three")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "read back already")
	assert.Equal(t, "center_already_read_back", again.NoActionReason)
}
