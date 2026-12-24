package delivery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// One transmission is often more than one thing, and the schema used to return
// exactly one intent. Whichever act the model happened to pick made the others
// disappear — and the one that disappeared was as likely to be the emergency as
// the pleasantry.

// saying is a model that returns several acts for one transmission, the way a
// real one does when a pilot says several things in a breath.
func saying(acts ...judgementStub) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if reply, answered := answerReadback(request, readBackCorrectly()); answered {
			return reply, nil
		}
		body, err := json.Marshal(actsOf(acts...))
		if err != nil {
			return contract.ModelResponse{}, err
		}
		return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: string(body)}, nil
	})
}

func alsoHeard(t *testing.T, result atcruntime.Result) []string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.pilot_turn_observed" {
			continue
		}
		var payload struct {
			Also []string `json:"also"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Also
	}
	return nil
}

// turns is a model that answers each transmission with its own list of acts, so
// one scenario can issue a clearance and then hear two things at once.
type turns struct {
	said  [][]judgementStub
	spoke int
}

func (s *turns) next(acts ...judgementStub) { s.said = append(s.said, acts) }

func (s *turns) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if reply, answered := answerReadback(request, readBackCorrectly()); answered {
		return reply, nil
	}
	if s.spoke >= len(s.said) {
		return contract.ModelResponse{}, assert.AnError
	}
	acts := s.said[s.spoke]
	s.spoke++
	body, err := json.Marshal(actsOf(acts...))
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: string(body)}, nil
}

// The case this whole change exists for. A pilot reads back a clearance and
// says, in the same breath, that there is smoke in the cockpit. "Readback
// correct" would be the worst thing this controller could say.
func TestAnEmergencyBehindAReadbackIsStillAnsweredFirst(t *testing.T) {
	model := &turns{}
	model.next(judgementStub{Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}})
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")

	// One turn, heard as both things, with the readback named first — the order
	// the pilot said them in, and the one a single-intent schema would have
	// kept.
	model.next(
		correctReadback(clearance),
		judgementStub{Intent: "distress", Confidence: 0.94, Slots: map[string]string{"problem": "smoke"}},
	)
	result, err := h.Pilot(context.Background(),
		"cleared as filed, squawk "+clearance.Squawk+", and we have smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category,
		"the readback was answered and the emergency was not")
	assert.Contains(t, alsoHeard(t, result), "readback",
		"the act that was not answered still has to be written down")
	assert.True(t, deliveryState(t, h).Emergency)
}

// Ordering is by what a controller deals with first, not by what the model
// listed first. A model that names the emergency last must not bury it.
func TestPriorityIsTheControllersAndNotTheModelsOrder(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "radio_check", Confidence: 0.9},
			judgementStub{Intent: "contact", Confidence: 0.9},
			judgementStub{Intent: "urgency", Confidence: 0.9, Slots: map[string]string{"problem": "minimum fuel"}},
		),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(),
		"delivery, test one two three, how do you read, and we are minimum fuel")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Equal(t, []string{"radio_check", "contact"}, alsoHeard(t, result),
		"the rest is ordered the way a controller would deal with it, so the "+
			"opening call that asked for nothing comes last")
}

// A question behind a readback is not an emergency and does not reorder
// anything. The readback is answered and the question is recorded for the
// milestone that will answer it.
func TestAQuestionBehindAReadbackDoesNotDisplaceIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95,
			Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")

	back := correctReadback(clearance)
	back.Confidence = 0.95
	model.turns = append(model.turns, back)
	result, err := h.Pilot(context.Background(),
		"cleared as filed, flight level two three zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

// Being asked for an IFR clearance and a VFR departure in one breath is not a
// controller's choice to make. Which rules a flight leaves under is the pilot's
// to say, and picking one would be saying it for them.
func TestOneTransmissionAskingForBothRulesIsRefused(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "clearance_request", Confidence: 0.9,
				Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
			judgementStub{Intent: "vfr_request", Confidence: 0.9},
		),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(),
		"delivery, test one two three, IFR to CYYZ, or actually VFR to the north")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "IFR or VFR")
	assert.Nil(t, deliveryState(t, h).Clearance, "nobody was cleared under rules nobody chose")
}

// An emergency does not become ambiguous because the same breath also asked for
// something. Somebody in trouble is answered.
func TestAnEmergencyOutranksAnAmbiguousRequest(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "clearance_request", Confidence: 0.9,
				Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}},
			judgementStub{Intent: "vfr_request", Confidence: 0.9},
			judgementStub{Intent: "distress", Confidence: 0.95, Slots: map[string]string{"problem": "engine fire"}},
		),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, or VFR, and we have an engine fire")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
}

// An act below the confidence gate is dropped rather than dragging the whole
// transmission down with it. A confident mayday behind a mumbled callsign is
// still a mayday.
func TestAnUncertainActIsDroppedAndTheRestIsStillHeard(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "contact", Confidence: 0.2},
			judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "fire"}},
		),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "...mumble... mayday, fire")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Equal(t, []string{"unknown"}, alsoHeard(t, result),
		"the uncertain act is recorded as something nobody could place, which is "+
			"what the gate means, rather than as the intent it was too weak to be")
}

// Everything below the gate is a transmission this controller did not
// understand, which it has an answer for.
func TestATransmissionEntirelyBelowTheGateIsSayAgain(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "clearance_request", Confidence: 0.2,
				Slots: map[string]string{"destination_icao": "CYYZ"}},
			judgementStub{Intent: "readback", Confidence: 0.1},
		),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "...")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// A model that returns more acts than a transmission can plausibly be is not
// answered by taking the first few: it has misread the turn, and a misread turn
// is a say again rather than a guess at which acts were real.
func TestTooManyActsIsRefusedRatherThanTruncated(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: saying(
			judgementStub{Intent: "contact", Confidence: 0.9},
			judgementStub{Intent: "radio_check", Confidence: 0.9},
			judgementStub{Intent: "clearance_request", Confidence: 0.9},
			judgementStub{Intent: "readback", Confidence: 0.9},
		),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "a very long run-on transmission")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
}
