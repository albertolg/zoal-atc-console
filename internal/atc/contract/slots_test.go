package contract_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestASlotWrittenAsANumberIsStillTheValue(t *testing.T) {
	var got struct {
		Slots contract.Slots `json:"slots"`
	}
	require.NoError(t, json.Unmarshal([]byte(
		`{"slots":{"altitude_ft":33000,"runway":"33L","heavy":true,"gone":null,"nested":{"a":1},"list":[1]}}`), &got))
	assert.Equal(t, contract.Slots{"altitude_ft": "33000", "runway": "33L", "heavy": "true"}, got.Slots)
}

func TestTheFirstSlotTheModelFilledIsTheValue(t *testing.T) {
	slots := contract.Slots{"level": "  ", "altitude_ft": " 33000 ", "altitude": "8000"}
	assert.Equal(t, "33000", slots.First("level", "altitude_ft", "altitude"))
	assert.Empty(t, slots.First("level", "runway"))
	var none contract.Slots
	assert.Empty(t, none.First("runway"))
}

// Toronto's parallels were renumbered in the navigation cycle, and the pilot
// reads the sign still painted at the end. A runway said by its old number means
// the end that number used to be, and everything the role compares it with
// afterwards — the runway in use, the hold, the wind — is written in the new
// names.
func TestARunwaySaidByItsOldNumberIsTheEndItNowHas(t *testing.T) {
	surface := contract.Surface{AirportID: "CYYZ", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
		{Ident: "06L", Former: "06R"},
		{Ident: "24R", Former: "24L"},
	}}}}

	for _, test := range []struct {
		name string
		said string
		want string
	}{
		{"an end the cycle renumbered", "24L", "24R"},
		{"an end the cycle renumbered, said by its new number", "24R", "24R"},
		{"the other end of the same runway", "06R", "06L"},
		{"a number said loosely", "runway 24 left", "24R"},
		{"a runway the field does not have is left alone", "05", "05"},
		{"nothing at all is left alone", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			slots := contract.Slots{"runway": test.said}
			slots.CurrentRunway(surface, "runway")
			assert.Equal(t, test.want, slots["runway"])
		})
	}

	// A slot the pilot never filled stays absent. Filling it with an empty
	// string would answer a role that asks whether it was said.
	absent := contract.Slots{}
	absent.CurrentRunway(surface, "runway")
	assert.NotContains(t, absent, "runway")
}

// A model that answers with a list instead of an object is answered with, not
// silently given no slots: the judgement fails loudly and the seat says "say
// again", rather than a pilot being asked to repeat a call they already made.
func TestASlotAnswerThatIsNotASetOfValuesFails(t *testing.T) {
	var got struct {
		Slots contract.Slots `json:"slots"`
	}
	assert.Error(t, json.Unmarshal([]byte(`{"slots":["runway","33L"]}`), &got))
}
