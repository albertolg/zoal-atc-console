package approach_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// phoned is Ottawa's approach position with the aircraft still on a centre's
// frequency two hundred miles out, the way an inquiry finds it.
func phoned(t *testing.T, inUse bool) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	h := working(t, approach.Dependencies{
		Model: &speaking{}, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, inUse, nil
		}),
	})
	h.Tune(132_450_000)
	return h
}

func ask(t *testing.T, h *scenario.Harness, topic contract.InquiryTopic) (contract.InquiryAnswer, []contract.DomainEvent) {
	t.Helper()
	body, err := json.Marshal(contract.Inquiry{ID: "turn-9:inquiry", Topic: topic})
	require.NoError(t, err)
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationInquiry, From: contract.RoleCenter, To: contract.RoleApproach,
		FromStation: "CZYZ_CTR", Payload: body,
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "the aircraft is not this position's; nothing is said to it")
	require.Len(t, result.Coordination, 1)
	effect := result.Coordination[0]
	assert.Equal(t, contract.CoordinationInquiryAnswer, effect.Kind)
	assert.Equal(t, contract.RoleCenter, effect.To)
	assert.Equal(t, "CZYZ_CTR", effect.StationID, "answered to the position that asked")
	answer, readable := (&contract.CoordinationEvent{Kind: effect.Kind, Payload: effect.Payload}).InquiryAnswer()
	require.True(t, readable)
	assert.Equal(t, "turn-9:inquiry", answer.ID)
	return answer, result.Events
}

// The centre phones and is told what this position would tell the pilot:
// the approach it runs and the runway it is to.
func TestApproachAnswersTheLandlineFromItsOwnPolicy(t *testing.T) {
	h := phoned(t, true)
	expected, events := ask(t, h, contract.InquiryExpectedApproach)
	assert.True(t, expected.Known)
	assert.Equal(t, "08R", expected.Runway)
	assert.Equal(t, "ILS", expected.Approach)
	assert.Empty(t, events, "answering takes nothing on")

	runway, _ := ask(t, h, contract.InquiryRunwayInUse)
	assert.True(t, runway.Known)
	assert.Equal(t, "08R", runway.Runway)
	assert.Empty(t, runway.Approach)
}

// A field whose configuration nobody can read is an honest "don't know".
func TestApproachSaysItDoesNotKnowRatherThanGuessing(t *testing.T) {
	answer, _ := ask(t, phoned(t, false), contract.InquiryExpectedApproach)
	assert.False(t, answer.Known)
	assert.Empty(t, answer.Runway)
}
