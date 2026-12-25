package center_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// phoningOpen is Center, the open tier on, on a flight to Ottawa whose arrival
// position it can phone.
func phoningOpen(t *testing.T, model *unplacedModel) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(), Settings: switched(true),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			airport, found := lookupAirports[icao]
			return airport, found, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Origin: "KSEA", Destination: "CYOW"}, true, nil
		}),
		Stations: contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
			if icao != "CYOW" {
				return nil, nil
			}
			return []contract.StationView{{ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA ARRIVAL",
				Role: contract.RoleApproach, FrequencyHz: 135_150_000}}, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	return h
}

// askedOttawa runs the question up to the point where the open tier phones
// Ottawa.
func askedOttawa(t *testing.T, model *unplacedModel) (*scenario.Harness, contract.Inquiry, atcruntime.Result) {
	t.Helper()
	h := phoningOpen(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, is Ottawa holding at all?")
	require.NoError(t, err)
	called, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	require.Nil(t, called.Transmission, "the pilot was stood by")
	require.Len(t, called.Coordination, 1, called.NoActionReason)
	effect := called.Coordination[0]
	assert.Equal(t, "CYOW_APP", effect.StationID)
	inquiry, readable := (&contract.CoordinationEvent{Kind: effect.Kind, Payload: effect.Payload}).Inquiry()
	require.True(t, readable)
	assert.Equal(t, contract.InquiryQuestion, inquiry.Topic)
	assert.Equal(t, "any holding expected for arrivals?", inquiry.Question)
	require.Len(t, called.Timers, 1, "a timer gives up on the reply")
	require.NotNil(t, centerState(t, h).Asking.Open, "the conversation is kept with the question")
	return h, inquiry, called
}

func phoneTurns() []contract.ModelResponse {
	return []contract.ModelResponse{
		toolCall("ask_position", map[string]any{"position": "destination_approach", "question": "any holding expected for arrivals?"}),
		{}, // written by onLookup, from what the reply held
	}
}

func TestTheOpenTierPhonesAndSaysWhatTheReplyHeld(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "holding at Ottawa", explain: "look_it_up", lookup: phoneTurns()}
	var heard string
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		heard = messages[len(messages)-1].Content
		return contract.ModelResponse{Text: `{"say":"Ottawa expects 10 minutes of holding.","confidence":0.9}`}
	}
	h, inquiry, _ := askedOttawa(t, model)

	body, err := json.Marshal(contract.InquiryAnswer{ID: inquiry.ID, Topic: inquiry.Topic, Known: true,
		Facts: []string{"arrival_delay: 10 minutes of holding"}})
	require.NoError(t, err)
	answered, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationInquiryAnswer, From: contract.RoleApproach, To: contract.RoleCenter,
		FromStation: "CYOW_APP", Payload: body})
	require.NoError(t, err)
	assert.Equal(t, "arrival_delay: 10 minutes of holding", heard, "the reply is the tool's result")
	require.Len(t, answered.Timers, 1)
	said, err := h.Fire(context.Background(), answered.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "Ottawa expects one zero minutes of holding.")
}

// After forty-five seconds with no reply the conversation carries on without
// it, and the pilot hears the same "unable" as without the call.
func TestAnUnansweredCallCarriesOnWithoutIt(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "holding at Ottawa", explain: "look_it_up", lookup: phoneTurns()}
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		assert.Equal(t, "no answer", messages[len(messages)-1].Content)
		return contract.ModelResponse{Text: `{"say":"","confidence":0.9}`}
	}
	h, _, called := askedOttawa(t, model)
	prepared, err := h.Fire(context.Background(), called.Timers[0])
	require.NoError(t, err)
	require.Len(t, prepared.Timers, 1)
	said, err := h.Fire(context.Background(), prepared.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "no information on that")
}
