package ground_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestRadioCheckRunsEntireGroundSlice(t *testing.T) {
	h := complexGround(t, judging("radio_check", 0.97, nil))
	h.Flight(contract.FlightView{
		ID: "aca123", Callsign: "Air Canada one two three", ActiveFrequencyHz: groundChannel,
	})

	result, err := h.Pilot(context.Background(), "ground, Air Canada one two three, radio check")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleGround, result.Transmission.Role)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Equal(t, "Air Canada one two three, you are readable.", result.Transmission.Text)
	assert.False(t, result.Transmission.RequiresReadback)
	// The first turn on the frequency records which airport this is about,
	// then the turn itself and the contact.
	assert.Len(t, result.Events, 3)
	assert.Equal(t, "ground.facility_worked", result.Events[0].Kind)
	assert.Equal(t, uint64(1), result.StateVersion)

	state := groundState(t, h)
	assert.Equal(t, "FAA-COMPLEX", state.Facility)
	assert.True(t, state.ContactEstablished)
	assert.Equal(t, uint64(1), state.PilotTurns)
	assert.Equal(t, "radio_check", state.LastIntent)
}

func TestInitialContactIsAnsweredAndRecorded(t *testing.T) {
	h := complexGround(t, judging("contact", 0.95, nil))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "ottawa ground, test one two three, gate twelve, information alpha")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, Ground, go ahead.", result.Transmission.Text)
	assert.True(t, groundState(t, h).ContactEstablished)
}

func TestGroundDoesNotAddressAircraftOffFrequency(t *testing.T) {
	calls := 0
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{}, nil
	})
	h := complexGround(t, model)
	h.Flight(contract.FlightView{ID: "aca123", Callsign: "ACA123"}).Tune(118000000)
	h.World(contract.WorldView{Tracks: []contract.Track{{
		ID: "track-b", Class: contract.TrackParticipant, FlightID: "flight-b",
	}}})

	result, err := h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_ground_frequency", result.NoActionReason)
	assert.Empty(t, result.Events)
	assert.Zero(t, calls, "frequency gating must happen before model invocation")
}

func TestDuplicateInputDoesNotRepeatGroundEffects(t *testing.T) {
	calls := 0
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.97,"slots":{}}`}, nil
	})
	h := complexGround(t, language)

	input := contract.Input{
		EventID: "same-turn", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: groundChannel},
		Station:    contract.StationView{ID: "FAA_COMPLEX_GND", Role: contract.RoleGround, FrequencyHz: groundChannel},
		Transcript: &contract.Transcript{Text: "radio check", TurnID: "same-turn"},
	}
	first, err := h.Execute(context.Background(), input)
	require.NoError(t, err)
	assert.False(t, first.Duplicate)
	require.NotNil(t, first.Transmission)

	second, err := h.Execute(context.Background(), input)
	require.NoError(t, err)
	assert.True(t, second.Duplicate)
	assert.Nil(t, second.Transmission, "an at-least-once retry must not speak twice")
	assert.Equal(t, 1, calls, "a committed input must not repeat model work")
}

func TestGroundPromptOwnsMessyLanguageAndControllerContext(t *testing.T) {
	var request contract.ModelRequest
	model := contract.LanguageModelFunc(func(_ context.Context, candidate contract.ModelRequest) (contract.ModelResponse, error) {
		request = candidate
		return contract.ModelResponse{Text: `{"intent":"radio_check","confidence":0.91,"slots":{}}`}, nil
	})
	h := complexGround(t, model)
	h.Flight(contract.FlightView{
		ID: "n123", Callsign: "November one two three", ActiveFrequencyHz: groundChannel,
	})

	result, err := h.Pilot(context.Background(), "ground, how are you reading this scratchy little radio?")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.NotContains(t, request.Prompt, `"callsign":"November one two three"`,
		"the model must extract claimed identity without seeing the expected answer")
	assert.Contains(t, request.Prompt, "never deciding which aircraft they are")
	assert.Contains(t, request.Prompt, "or invent any ATC clearance, taxi route, runway crossing or instruction")
	assert.Equal(t, contract.ModelTaskJudge, request.Task)
	assert.Equal(t, contract.RoleGround, request.Role)
}

func TestMalformedOrUnavailableModelGetsSafeSayAgain(t *testing.T) {
	tests := map[string]contract.LanguageModel{
		"malformed": contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{Text: "certainly taxi them"}, nil
		}),
		"failed": contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, fmt.Errorf("provider timed out")
		}),
		"unconfigured": nil,
	}
	for name, language := range tests {
		t.Run(name, func(t *testing.T) {
			h := complexGround(t, language)
			h.World(at("gate12"))
			result, err := h.Pilot(context.Background(), "uh something")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
			assert.Equal(t, "TEST123, say again.", result.Transmission.Text)
		})
	}
}

func TestGroundRetriesOneUnreadableModelCompletion(t *testing.T) {
	calls := 0
	var requestIDs []string
	model := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		requestIDs = append(requestIDs, request.ID)
		if calls == 1 {
			return contract.ModelResponse{Text: `{"intent":"radio_check","slots:{}}`}, nil
		}
		return contract.ModelResponse{Text: `{"intent":"radio_check","confidence":0.95,"slots":{}}`}, nil
	})
	h := complexGround(t, model)

	result, err := h.Pilot(context.Background(), "Ground, radio check")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "you are readable")
	assert.Equal(t, 2, calls)
	require.Len(t, requestIDs, 2)
	assert.NotEqual(t, requestIDs[0], requestIDs[1],
		"the retry must not resolve to the same cached malformed completion")
	assert.Contains(t, requestIDs[1], ":again:1")
}

func TestLowConfidenceCannotAuthorizeTaxi(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.40, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "maybe taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.False(t, result.Transmission.RequiresReadback)
	assert.Nil(t, groundState(t, h).Taxi, "a discarded judgement cannot leave an instruction behind")
}

func TestTaxiWithoutADiagramStandsThePilotByAndIssuesNothing(t *testing.T) {
	module := ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.94, map[string]string{"destination": "runway 07"}),
	})
	h, err := scenario.New(module)
	require.NoError(t, err)
	h.Tune(groundChannel)

	result, err := h.Pilot(context.Background(), "ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Equal(t, "TEST123, stand by.", result.Transmission.Text)

	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state ground.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	assert.Nil(t, state.Taxi)
	assert.Equal(t, "no_surface_source", state.LastSurfaceIssue)
}

func TestCatalogNamesEveryGapItLeaves(t *testing.T) {
	seen := map[string]bool{}
	for _, entry := range ground.UseCases() {
		assert.False(t, seen[entry.ID], "duplicate use case id %s", entry.ID)
		seen[entry.ID] = true
		assert.NotEmpty(t, entry.Description)
		assert.Contains(t, []ground.UseCaseStatus{
			ground.StatusImplemented, ground.StatusPartial,
			ground.StatusMissing, ground.StatusDeferred,
		}, entry.Status, "%s has an unknown status", entry.ID)
		if entry.Status != ground.StatusImplemented {
			assert.NotEmpty(t, entry.Note, "%s is unfinished and says nothing about why", entry.ID)
		}
	}
	assert.NotEmpty(t, seen)
}

func TestGroundStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := ground.New(ground.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "tower.something", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Ground must refuse to reduce another controller's event")
}

// Schema 2 is no longer readable, and saying so is the right answer.
//
// It predated crossing request identities and stored one receipt bit for a
// crossing this position coordinated. None of that exists now — the crossing
// is Tower's — so there is nothing to migrate it into, and a worker that
// invented an empty state from it would be a controller that had forgotten an
// aircraft mid-taxi without anybody noticing.
func TestGroundRefusesSchemaTwoState(t *testing.T) {
	module := ground.New(ground.Dependencies{})
	legacy, err := json.Marshal(map[string]any{
		"schemaVersion":      2,
		"contactEstablished": true,
		"lastIntent":         "crossing_request",
	})
	require.NoError(t, err)

	_, err = module.Reduce(legacy, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "state schema 2")
}
