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

// toOttawaArrival is Center working an aircraft filed to Ottawa, which
// publishes an approach position to phone.
func toOttawaArrival(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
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

// phoning asks the question and returns the inquiry Center sent.
func phoning(t *testing.T, named ...string) (*scenario.Harness, *unplacedModel, contract.Inquiry, atcruntime.Result) {
	t.Helper()
	model := &unplacedModel{intent: "off_procedure", facts: named}
	h := toOttawaArrival(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, what approach are they running into Ottawa?")
	require.NoError(t, err)
	require.Len(t, heard.Timers, 1)
	sent, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	require.Nil(t, sent.Transmission, "the pilot was stood by; nothing more is said until the reply")
	require.Len(t, sent.Coordination, 1, sent.NoActionReason)
	call := sent.Coordination[0]
	assert.Equal(t, contract.CoordinationInquiry, call.Kind)
	assert.Equal(t, contract.RoleApproach, call.To)
	assert.Equal(t, "CYOW_APP", call.StationID, "the destination's own approach position")
	inquiry, readable := (&contract.CoordinationEvent{Kind: call.Kind, Payload: call.Payload}).Inquiry()
	require.True(t, readable)
	require.Len(t, sent.Timers, 1, "a timer gives up on the reply")
	return h, model, inquiry, sent
}

func reply(t *testing.T, h *scenario.Harness, answer contract.InquiryAnswer) atcruntime.Result {
	t.Helper()
	body, err := json.Marshal(answer)
	require.NoError(t, err)
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationInquiryAnswer, From: contract.RoleApproach, To: contract.RoleCenter,
		FromStation: "CYOW_APP", Payload: body,
	})
	require.NoError(t, err)
	return result
}

func TestCenterPhonesTheDestinationAndRelaysItsAnswer(t *testing.T) {
	h, model, inquiry, _ := phoning(t, "ask_position:destination_approach:expected_approach")
	assert.Equal(t, contract.InquiryExpectedApproach, inquiry.Topic)
	assert.Contains(t, model.asked[contract.ModelTaskAnswer], "phone Ottawa Arrival")

	answered := reply(t, h, contract.InquiryAnswer{ID: inquiry.ID, Topic: inquiry.Topic, Known: true,
		Runway: "25", Approach: "ILS"})
	require.Nil(t, answered.Transmission, "worked out, and said on the next activation")
	require.Len(t, answered.Timers, 1)
	said, err := h.Fire(context.Background(), answered.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "Ottawa Arrival advises expect the ILS approach runway two five.")
}

// When the pilot asks something else alongside the landline question, both
// answers are said together.
func TestTheRestOfTheQuestionIsSaidWithTheReply(t *testing.T) {
	h, _, inquiry, _ := phoning(t, "ask_position:destination_approach:runway_in_use", "field_elevation:CYOW")
	answered := reply(t, h, contract.InquiryAnswer{ID: inquiry.ID, Topic: inquiry.Topic, Known: true, Runway: "07"})
	said, err := h.Fire(context.Background(), answered.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "Ottawa Arrival advises landing runway zero seven, Ottawa field elevation three seven four feet.")
}

// A position that never answers still leaves the pilot with an answer once the
// wait is over.
func TestNoReplyIsStillAnAnswer(t *testing.T) {
	h, _, _, sent := phoning(t, "ask_position:destination_approach:expected_approach")
	said := scenario.AnswerNow(t, h, sent)
	assert.Contains(t, said.Text, "unable, Approach will have that after your handoff.")
}

// An answer to a question this position did not ask, or has given up on, is not
// said.
func TestAStaleReplyIsNotSaid(t *testing.T) {
	h, _, inquiry, _ := phoning(t, "ask_position:destination_approach:expected_approach")
	stale := reply(t, h, contract.InquiryAnswer{ID: "someone-else", Topic: inquiry.Topic, Known: true, Runway: "25"})
	assert.Nil(t, stale.Transmission)
	assert.Empty(t, stale.Timers)
	assert.Equal(t, "center_inquiry_answer_not_awaited", stale.NoActionReason)
}

// The call is offered only when there is a position to phone.
func TestNoApproachPositionMeansNoLandline(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "the approach at Ottawa", explain: "approach_handles_it"}
	h := lookingUp(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, what approach into Ottawa?")
	require.NoError(t, err)
	scenario.AnswerNow(t, h, heard)
	assert.NotContains(t, model.asked[contract.ModelTaskAnswer], "ask_position")
}
