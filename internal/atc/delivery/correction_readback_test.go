package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// asksForWhatItWasShown is the readback check as the live model behaved: the
// first readback has its altitude wrong, and after that it wants a squawk
// whenever the instruction it is shown contains one.
type asksForWhatItWasShown struct {
	*speaking
	checks int
	shown  []string
}

func (a *asksForWhatItWasShown) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if request.Task != contract.ModelTaskReadback {
		return a.speaking.Invoke(ctx, request)
	}
	a.checks++
	_, facts, _ := strings.Cut(request.Prompt, "The instruction and the reply:")
	a.shown = append(a.shown, facts)
	verdict := readBackCorrectly()
	switch {
	case a.checks == 1:
		verdict = readBackWrongly("altitude", "23000", "1500")
	case strings.Contains(facts, "squawk"):
		verdict = leftOut("squawk", "4776")
	}
	reply, _ := answerReadback(request, verdict)
	return reply, nil
}

// Out of Ottawa: "negative, climb and maintain one two thousand" was answered
// "initial climb 12000", and checked against the whole clearance it was found
// to have no squawk in it — "read back squawk". The readback owed after a
// correction is the correction's.
func TestTheReadbackAfterACorrectionIsTheCorrections(t *testing.T) {
	model := &asksForWhatItWasShown{speaking: &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
		{Intent: "readback", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95},
	}}}
	h := ottawa(t, model)
	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	corrected, err := h.Pilot(context.Background(),
		"cleared to CYYZ as filed, climb and maintain 1/2000, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, corrected.Transmission)
	require.Contains(t, corrected.Transmission.Text, "negative, climb and maintain")

	result, err := h.Pilot(context.Background(), "climb and maintain flight level two three zero, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "read back squawk")
	assert.True(t, deliveryState(t, h).Clearance.ReadBack, "the correction read back completes the clearance")
	require.Len(t, model.shown, 2)
	// The facts the check was handed, not the instructions around them, which
	// name squawks among the words a recogniser mishears.
	shown := model.shown[1]
	if at := strings.Index(shown, `{"controller_said"`); at >= 0 {
		shown = shown[at:]
	}
	assert.NotContains(t, shown, "squawk", "checked against the correction, not the whole clearance")
}
