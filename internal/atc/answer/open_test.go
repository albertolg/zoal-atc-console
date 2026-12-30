package answer_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var montreal = []answer.Ground{{Tool: "field_weather", Args: map[string]string{"icao": "CYUL"}, Found: true,
	Result: "CYUL observed 1700Z: wind 240 at 12 knots gusting 20, visibility 15 SM, scattered 3500 ft, temperature 7, dewpoint -2, altimeter 29.88"}}

func TestASentenceIsSaidOnlyWhenEveryNumberCameFromATool(t *testing.T) {
	for sentence, why := range map[string]string{
		"Montreal at 1700Z, wind 240 at 12 gusting 20, altimeter 29.88": "",
		"Montreal reports scattered at 3500, temperature 7":             "",
		"Montreal altimeter 29.92":                                      "ungrounded_number:29.92",
		"Montreal wind 270 at 12":                                       "ungrounded_number:270",
		"Montreal altimeter two niner eight eight":                      "numbers_in_words",
		"Montreal altimeter niner":                                      "numbers_in_words",
		"Two aircraft at Montreal: one at 3500, another at 7":           "",
		"descend now, Montreal altimeter 29.88":                         "authority:descend",
		"expect runway 24 at Montreal":                                  "authority:expect",
		"ACA255, Montreal altimeter 29.88":                              "names_the_aircraft",
		strings.Repeat("Montreal ", 26):                                 "too_long",
	} {
		assert.Equal(t, why, answer.Grounded(sentence, montreal, []string{"ACA255"}), sentence)
	}
	assert.Equal(t, "no_lookup_found", answer.Grounded("altimeter 29.88",
		[]answer.Ground{{Tool: "field_weather", Result: "altimeter 29.88", Found: false}}, nil),
		"a lookup that found nothing grounds nothing")
	assert.Equal(t, "", answer.Grounded("Ottawa Tower is on 118.7",
		[]answer.Ground{{Tool: "facility_frequency", Result: "Ottawa Tower 118.700", Found: true}}, nil),
		"the same value written shorter is the same number")
	assert.Equal(t, "ungrounded_number:24", answer.Grounded("Montreal wind 24",
		montreal, nil), "a number inside another is not the number")
}

// scripted is a model that plays a conversation: one reply per round, and a
// record of what it was sent.
type scripted struct {
	turns []contract.ModelResponse
	sent  []contract.ModelRequest
	fail  bool
}

func (s *scripted) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	s.sent = append(s.sent, request)
	if s.fail {
		return contract.ModelResponse{}, errors.New("provider down")
	}
	turn := s.turns[0]
	s.turns = s.turns[1:]
	turn.RequestID, turn.Task = request.ID, request.Task
	return turn, nil
}

func call(name string, args map[string]any) contract.ModelResponse {
	return contract.ModelResponse{Thinking: "I should look that up",
		ToolCalls: []contract.ModelToolCall{{Name: name, Arguments: args}}}
}

func say(text string) contract.ModelResponse { return contract.ModelResponse{Text: text} }

func weatherTool(runs *int) answer.Tool {
	return answer.Tool{Name: "field_weather", Detail: "METAR", Params: []answer.Param{{Name: "icao"}},
		Run: func(args map[string]string) (string, bool) {
			*runs++
			if strings.ToUpper(args["icao"]) != "CYUL" {
				return "", false
			}
			return montreal[0].Result, true
		}}
}

func open(t *testing.T, model contract.LanguageModel, tools ...answer.Tool) answer.OpenAnswer {
	t.Helper()
	found, err := answer.Open(context.Background(), answer.OpenRequest{
		Model: model, Role: contract.RoleCenter, Tools: tools, Callsign: []string{"ACA255"},
		Said: "what's Montreal doing weather-wise", ID: "turn-1",
	})
	require.NoError(t, err)
	return found
}

func TestTheOpenTierLooksUpAndSaysWhatItFound(t *testing.T) {
	runs := 0
	model := &scripted{turns: []contract.ModelResponse{
		call("field_weather", map[string]any{"icao": "CYUL"}),
		say(`{"say":"Montreal wind 240 at 12 gusting 20, altimeter 29.88","confidence":0.9}`),
	}}
	found := open(t, model, weatherTool(&runs))
	require.True(t, found.Said(), found.Refused)
	assert.Equal(t, "Montreal wind 240 at 12 gusting 20, altimeter 29.88", found.Sentence)
	require.Len(t, found.Grounds, 1)
	assert.Equal(t, "CYUL", found.Grounds[0].Args["icao"])

	require.Len(t, model.sent, 2)
	second := model.sent[1].Conversation
	require.NotNil(t, second)
	assistant := second.Messages[len(second.Messages)-2]
	assert.Equal(t, "I should look that up", assistant.Thinking, "the turn is carried back whole")
	assert.Equal(t, montreal[0].Result, second.Messages[len(second.Messages)-1].Content)
	assert.NotEqual(t, model.sent[0].Prompt, model.sent[1].Prompt, "each round is its own fingerprint")
	assert.Equal(t, contract.ModelTaskLookup, model.sent[0].Task)
}

func TestARepeatedCallIsNotRunTwice(t *testing.T) {
	runs := 0
	model := &scripted{turns: []contract.ModelResponse{
		call("field_weather", map[string]any{"icao": "CYUL"}),
		call("field_weather", map[string]any{"icao": "cyul"}),
		say(`{"say":"Montreal altimeter 29.88","confidence":0.9}`),
	}}
	found := open(t, model, weatherTool(&runs))
	assert.Equal(t, 1, runs)
	assert.True(t, found.Said())
	last := model.sent[2].Conversation
	assert.Empty(t, last.Tools, "the last round is offered no tools, so it has to answer")
}

func TestAnUnknownToolOrValueRunsNothing(t *testing.T) {
	runs := 0
	choice := answer.Tool{Name: "facility_frequency", Params: []answer.Param{{Name: "service", Values: []string{"tower"}}},
		Run: func(map[string]string) (string, bool) { runs++; return "118.700", true }}
	model := &scripted{turns: []contract.ModelResponse{
		call("notam_lookup", map[string]any{"icao": "CYUL"}),
		call("facility_frequency", map[string]any{"service": "clearance"}),
		say(`{"say":"","confidence":0.9}`),
	}}
	found := open(t, model, choice)
	assert.Zero(t, runs)
	assert.False(t, found.Said())
	assert.Equal(t, "nothing_found", found.Refused)
	assert.Contains(t, model.sent[1].Conversation.Messages[3].Content, "no such lookup")
}

func TestASentenceThatFailsTheCheckIsRefusedNotRepaired(t *testing.T) {
	runs := 0
	found := open(t, &scripted{turns: []contract.ModelResponse{
		call("field_weather", map[string]any{"icao": "CYUL"}),
		say(`{"say":"Montreal altimeter 29.92, descend when ready","confidence":0.9}`),
	}}, weatherTool(&runs))
	assert.False(t, found.Said())
	assert.Equal(t, "authority:descend", found.Refused)
	assert.Equal(t, "Montreal altimeter 29.92, descend when ready", found.Draft)
}

// A model that answers from memory was spoken when its sentence held no number:
// asked who was next, one said "Chicago Center is next." without a lookup, and
// it was New York (#1411).
func TestASentenceNothingWasLookedUpForIsNotSaid(t *testing.T) {
	const fromMemory = `{"say":"Chicago Center is next.","confidence":0.9}`
	runs := 0
	unasked := open(t, &scripted{turns: []contract.ModelResponse{say(fromMemory)}}, weatherTool(&runs))
	assert.False(t, unasked.Said())
	assert.Equal(t, "no_lookup_found", unasked.Refused)
	assert.Equal(t, "Chicago Center is next.", unasked.Draft)

	foundNothing := open(t, &scripted{turns: []contract.ModelResponse{
		call("field_weather", map[string]any{"icao": "KBOS"}), say(fromMemory),
	}}, weatherTool(&runs))
	assert.False(t, foundNothing.Said())
	assert.Equal(t, "no_lookup_found", foundNothing.Refused)
}

func TestAProviderThatFailsSaysNothing(t *testing.T) {
	runs := 0
	found := open(t, &scripted{fail: true}, weatherTool(&runs))
	assert.False(t, found.Said())
	assert.Contains(t, found.Refused, "provider")
}

func TestTheGateOptionNamesNoRequestForAuthority(t *testing.T) {
	assert.Equal(t, "look_it_up", answer.LookItUpOption().Key)
	assert.Contains(t, answer.LookItUpOption().Detail, "Never a request to do something")
}
