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

// The simulator's signs may still show a runway's former number. A runway said
// by it is the end that number belonged to, and is replaced by the current name
// that everything else is compared in.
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

	// A slot the pilot never filled stays absent, so that a role can still ask
	// whether it was said.
	absent := contract.Slots{}
	absent.CurrentRunway(surface, "runway")
	assert.NotContains(t, absent, "runway")
}

// A list instead of an object fails the judgement rather than passing as one
// with no slots.
func TestASlotAnswerThatIsNotASetOfValuesFails(t *testing.T) {
	var got struct {
		Slots contract.Slots `json:"slots"`
	}
	assert.Error(t, json.Unmarshal([]byte(`{"slots":["runway","33L"]}`), &got))
}
