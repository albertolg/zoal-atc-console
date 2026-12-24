package answer_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var known = map[string]bool{"CYOW": true, "CYUL": true}

var catalogueUnderTest = []answer.Lookup{
	{Key: "field_weather", Detail: "the latest observation at an airport", Args: []answer.Arg{{
		Name: "icao", Accept: func(value string) (string, bool) {
			icao := strings.ToUpper(value)
			return icao, known[icao]
		},
	}}},
	{Key: "facility_frequency", Detail: "a published frequency", Args: []answer.Arg{
		{Name: "icao", Accept: func(value string) (string, bool) { return strings.ToUpper(value), known[strings.ToUpper(value)] }},
		{Name: "service", Values: []string{"ground", "tower"}},
	}},
}

func askLooking(t *testing.T, body string, seen *contract.ModelRequest) answer.Answer {
	t.Helper()
	result, err := answer.Ask(context.Background(), answer.Request{
		Model: replies(body, seen), Role: contract.RoleCenter,
		Facts: sheet, Lookups: catalogueUnderTest, Input: transmission("say Montreal weather"),
	})
	require.NoError(t, err)
	return result
}

func TestALookupComesBackWithItsArgumentsAsTheRoleSpellsThem(t *testing.T) {
	result := askLooking(t, `{"facts":["field_weather:cyul","facility_frequency:CYOW:Tower","altimeter"],"unable":"","confidence":0.9}`, nil)
	require.True(t, result.Answered())
	assert.Equal(t, []string{"altimeter"}, result.Keys)
	require.Len(t, result.Calls, 2)
	assert.Equal(t, "field_weather:CYUL", result.Calls[0].String())
	assert.Equal(t, "facility_frequency:CYOW:tower", result.Calls[1].String())
}

func TestALookupOutsideItsDomainIsDroppedLikeAnInventedKey(t *testing.T) {
	for _, named := range []string{
		"field_weather:KXYZ",               // not an airport the role knows
		"field_weather",                    // no argument
		"field_weather:CYOW:extra",         // one too many
		"facility_frequency:CYOW:approach", // not in the enumeration
		"notam_lookup:CYOW",                // not a lookup at all
	} {
		result := askLooking(t, `{"facts":["`+named+`"],"unable":"","confidence":0.9}`, nil)
		assert.False(t, result.Answered(), named)
		assert.Equal(t, answer.Unanswered, result.Result, "%s names nothing offered and says nothing about why", named)
	}
}

func TestOneLookupNamedTwiceIsOneCall(t *testing.T) {
	result := askLooking(t, `{"facts":["field_weather:CYUL","field_weather:cyul"],"unable":"","confidence":0.9}`, nil)
	assert.Len(t, result.Calls, 1)
}

func TestTheLookupsAreInThePromptUnderTheirOwnVersion(t *testing.T) {
	var seen contract.ModelRequest
	askLooking(t, `{"facts":[],"unable":"x","confidence":0.9}`, &seen)
	assert.Equal(t, answer.LookupPromptVersion, seen.PromptVersion)
	assert.Contains(t, seen.Prompt, `"lookups_this_position_can_make"`)
	assert.Contains(t, seen.Prompt, `"takes":"icao:service"`)
	assert.Contains(t, seen.Prompt, `service is one of ground, tower`)
	assert.Contains(t, seen.Prompt, "Lookups: this position can also find out")
}

func TestASeatWithOnlyLookupsCanStillAsk(t *testing.T) {
	result, err := answer.Ask(context.Background(), answer.Request{
		Model: replies(`{"facts":["field_weather:CYOW"],"unable":"","confidence":0.9}`, nil),
		Role:  contract.RoleCenter, Lookups: catalogueUnderTest, Input: transmission("Ottawa weather"),
	})
	require.NoError(t, err)
	assert.True(t, result.Answered())
}

func TestACatalogueThatCannotBeAnsweredIsRefused(t *testing.T) {
	accept := func(string) (string, bool) { return "", false }
	for name, lookups := range map[string][]answer.Lookup{
		"no key":           {{Args: []answer.Arg{{Name: "icao", Accept: accept}}}},
		"no argument":      {{Key: "field_weather"}},
		"no domain":        {{Key: "field_weather", Args: []answer.Arg{{Name: "icao"}}}},
		"twice":            {{Key: "x", Args: []answer.Arg{{Name: "a", Accept: accept}}}, {Key: "x", Args: []answer.Arg{{Name: "a", Accept: accept}}}},
		"a fact's key":     {{Key: "altimeter", Args: []answer.Arg{{Name: "icao", Accept: accept}}}},
		"colon in the key": {{Key: "a:b", Args: []answer.Arg{{Name: "icao", Accept: accept}}}},
	} {
		_, err := answer.Ask(context.Background(), answer.Request{
			Model: replies(`{}`, nil), Role: contract.RoleCenter,
			Facts: sheet, Lookups: lookups, Input: transmission("x"),
		})
		assert.Error(t, err, name)
	}
}

func TestTheDeskReportsLookupsWithTheFacts(t *testing.T) {
	found := towerQuestions.Find(context.Background(),
		replies(`{"facts":["altimeter","field_weather:CYUL"],"unable":"","confidence":0.9}`, nil),
		sheet, catalogueUnderTest, answer.Situation{}, said("", 3), answer.Question{Said: "Montreal weather and our altimeter"}, 1)
	require.True(t, found.Answered())
	assert.Equal(t, []string{"altimeter", "field_weather:CYUL"}, found.Reported())
}
