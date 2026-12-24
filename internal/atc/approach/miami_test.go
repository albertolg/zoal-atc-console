package approach_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Miami on 18 November ACA255 was told to expect the visual, had to ask
// for vectors, was switched to "vectors ILS" without a word, declared mayday,
// was turned away from the runway it asked for, and was told "roger, say
// intentions" to everything it said after that (A53). These are those turns at
// the fixture field.

func readbackOf(runway string) judgementStub {
	return judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": runway}}
}

// Vectored for the visual, and asking for vectors again with no kind named:
// still the visual. Into Miami it became "vectors ILS runway zero niner".
func TestVectorsForTheVisualStayTheVisualWhenAskedAgain(t *testing.T) {
	h := atAUSField(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.94, Slots: map[string]string{"approach": "visual"}},
		readbackOf("08R"),
		{Intent: "approach_request", Confidence: 0.93},
	}}, relativeTo(-10, 4, 250, 8000))
	pilotSays(t, h, "approach, test one two three with you")

	first := pilotSays(t, h, "request vectors for the visual")
	require.Contains(t, first, "visual")
	require.NotNil(t, approachState(t, h).Vectoring)
	assert.True(t, approachState(t, h).Vectoring.Visual)
	_, err := h.Pilot(context.Background(), "turn heading, vectors for the visual")
	require.NoError(t, err)

	again, err := h.Advance(flown).World(relativeTo(-8, 4, 280, 3000)).Pilot(context.Background(), "request vectors to final")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.NotContains(t, again.Transmission.Text, "ILS", "the approach was changed without a word")
	assert.Contains(t, again.Transmission.Text, "visual")
}

// Mayday, on a base a mile and a half beside the localizer and two miles
// inside where final is normally joined: turned in and cleared, not sent away
// to join further out.
func TestAMaydayInsideTheGateIsTurnedInAndCleared(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns,
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"runway": "08R"}})
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	h.Advance(flown).World(relativeTo(12.7, 1.4, trueCourse08R+57, 3000))
	result, err := h.Pilot(context.Background(), "mayday mayday, request landing runway zero eight right immediately")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	text := result.Transmission.Text
	assert.Contains(t, text, "roger mayday")
	assert.Contains(t, text, "cleared ILS runway zero eight right approach")
	// From a heading of one five six, toward the centreline is left onto an
	// intercept; away from the field would be two-something or more.
	assert.Contains(t, text, "turn left heading one one zero")
}

// Reporting established on the localizer with no clearance yet: cleared, and
// never "unable localizer" at a field whose localizer is the ILS's.
func TestEstablishedOnTheLocalizerIsCleared(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns, judgementStub{Intent: "approach_request", Confidence: 0.92,
		Slots: map[string]string{"established": "yes", "approach": "localizer", "runway": "08R"}})
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	h.Advance(flown).World(relativeTo(8, 0.1, trueCourse08R, 3000))
	text := pilotSays(t, h, "established localizer runway zero eight right")
	assert.NotContains(t, text, "unable")
	assert.Contains(t, text, "cleared ILS runway zero eight right approach")
	assert.NotContains(t, text, "heading", "already on it")
}

// In an emergency with the runway already known, what the pilot says next is
// answered with the next thing to do, not "say intentions" again.
func TestAnEmergencyWithKnownIntentionsIsNotAskedForThemAgain(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns,
		judgementStub{Intent: "distress", Confidence: 0.98},
		judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}},
		readbackOf("08R"),
		judgementStub{Intent: "off_procedure", Confidence: 0.9})
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	asked := pilotSays(t, h, "mayday mayday mayday")
	require.Contains(t, asked, "say nature of emergency and intentions")
	pilotSays(t, h, "request runway zero eight right")
	_, err = h.Pilot(context.Background(), "heading, runway zero eight right")
	require.NoError(t, err)

	next, err := h.Advance(flown).Pilot(context.Background(), "heading one five zero")
	require.NoError(t, err)
	require.NotNil(t, next.Transmission)
	assert.NotContains(t, next.Transmission.Text, "say intentions")
}

// The approach cleared and read back: the handoff to Tower goes with the
// emergency, and asking for Tower is answered with it.
func TestAFrequencyChangeRequestIsTheHandoffAndCarriesTheEmergency(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns,
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"runway": "08R", "problem": "engine failure"}},
		readbackOf("08R"),
		judgementStub{Intent: "frequency_change", Confidence: 0.94},
		judgementStub{Intent: "off_procedure", Confidence: 0.9})
	h := vectoring(t, model, relativeTo(12, -3, 69, 3000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	cleared := pilotSays(t, h, "mayday mayday, engine failure, request runway zero eight right")
	require.Contains(t, cleared, "cleared")
	_, err = h.Pilot(context.Background(), "three thousand until established, cleared ILS zero eight right")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Approach.ReadBack)

	handed, err := h.World(relativeTo(11, -2, 69, 3000)).Pilot(context.Background(), "request frequency change to tower")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	assert.Equal(t, "TEST123, contact Tower one one eight point eight.", handed.Transmission.Text)
	require.Len(t, handed.Coordination, 1)
	var payload struct {
		Emergency string `json:"emergency"`
		Problem   string `json:"problem"`
	}
	require.NoError(t, json.Unmarshal(handed.Coordination[0].Payload, &payload))
	assert.Equal(t, "distress", payload.Emergency)
	assert.Equal(t, "engine failure", payload.Problem)

	// "One one eight point eight, good day" is owed nothing.
	bye, err := h.Pilot(context.Background(), "118.8 good day")
	require.NoError(t, err)
	assert.Nil(t, bye.Transmission)
}

// Read back, and still turning to it: the heading is not said again. Into
// Miami "turn right heading two four five" was repeated fourteen seconds after
// the readback, with the aircraft halfway round.
func TestAHeadingTheAircraftIsTurningToIsNotSaidAgain(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns, judgementStub{Intent: "readback", Confidence: 0.95})
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	vectors := pilotSays(t, h, "request vectors for the ILS runway zero eight right")
	require.Contains(t, vectors, "heading")
	assigned := *approachState(t, h).Assigned
	_, err := h.Pilot(context.Background(), "heading, vectors ILS zero eight right")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Assigned.ReadBack)

	said := contract.SpokenDigits(fmt.Sprintf("heading %03d", assigned.HeadingDeg))
	for _, behind := range []float64{17, 18} {
		turning := relativeTo(-10, 4, assigned.HeadingTrueDeg-behind, 8000)
		result, err := h.Advance(15*time.Second).World(turning).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, said, "said again %v degrees short of it", behind)
		}
	}
}

// Not cleared, or cleared and not yet read back: nobody is sent to Tower.
func TestTheHandoffWaitsForTheClearanceReadback(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(12, -3, 69, 3000))
	cleared := pilotSays(t, h, "request vectors for the ILS runway zero eight right")
	require.Contains(t, cleared, "cleared")

	quiet, err := h.Advance(2*time.Second).World(relativeTo(8, 0.1, trueCourse08R, 3000)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if quiet.Transmission != nil {
		assert.NotContains(t, quiet.Transmission.Text, "contact Tower")
	}
}
