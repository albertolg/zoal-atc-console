package approach_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestRadioCheckRunsEntireApproachSlice(t *testing.T) {
	h := ottawa(t, judging("radio_check", 0.95, nil))

	result, err := h.Pilot(context.Background(), "approach, how do you read")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleApproach, result.Transmission.Role)
	assert.Equal(t, "TEST123, readability five.", result.Transmission.Text)
	assert.False(t, approachState(t, h).Identified)
}

func TestApproachDoesNotAddressAircraftOffFrequency(t *testing.T) {
	calls := 0
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{}, nil
	})
	h := ottawa(t, model)
	h.Tune(towerChannel)

	result, err := h.Pilot(context.Background(), "approach, with you at eight thousand")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_approach_frequency", result.NoActionReason)
	assert.Zero(t, calls, "frequency gating must happen before model invocation")
}

func TestCheckInIsIdentifiedAndToldTheApproachToExpect(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"distance_nm": "15", "direction": "northeast", "altitude_ft": "8000", "runway": "25",
	}))
	h.World(out(15, 45, 8000))

	result, err := h.Pilot(context.Background(),
		"ottawa approach, one five miles northeast, descending eight thousand, landing two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact, one five miles northeast of Ottawa. "+
		"Expect RNAV Zulu runway two five approach.", result.Transmission.Text)

	state := approachState(t, h)
	assert.True(t, state.Identified)
	assert.Equal(t, 8000, state.ReportedAltitudeFt)
	assert.Equal(t, "25", state.Runway)
	assert.Nil(t, state.Approach)
}

// A position report that does not match the target identifies nothing, and
// saying "radar contact" to it would be identifying the wrong aircraft.
func TestAPositionReportThatDoesNotMatchIsNotIdentification(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"distance_nm": "15", "direction": "northeast",
	}))
	h.World(out(4, 200, 3000))

	result, err := h.Pilot(context.Background(), "approach, one five miles northeast")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact not established, say position.", result.Transmission.Text)
	assert.False(t, approachState(t, h).Identified)
}

func TestAReportedDirectionThatDoesNotMatchIsNotIdentification(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"distance_nm": "15", "direction": "southwest",
	}))
	h.World(out(15, 45, 8000))

	result, err := h.Pilot(context.Background(), "approach, one five miles southwest")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact not established, say position.", result.Transmission.Text)
	assert.False(t, approachState(t, h).Identified)
}

// An estimate is an estimate: a report a couple of miles out is the same
// aircraft, and refusing it would refuse identification to pilots who are right.
func TestARoundedPositionReportIsStillTheSameAircraft(t *testing.T) {
	h := ottawa(t, judging("check_in", 0.95, map[string]string{
		"distance_nm": "15", "direction": "north",
	}))
	h.World(out(12, 45, 8000))

	result, err := h.Pilot(context.Background(), "approach, one five miles north")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.True(t, approachState(t, h).Identified)
}

func TestFieldInSightIsClearedForTheVisualApproach(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})

	result, err := h.Pilot(context.Background(), "we have the field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.Equal(t, "TEST123, cleared visual approach runway two five.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.Len(t, result.Timers, 1)
	assert.Equal(t, "approach.readback_overdue", result.Timers[0].Kind)

	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "visual", state.Approach.Kind)
	assert.Equal(t, "25", state.Approach.Runway)
}

// 7-4-3 allows the visual with no weather for the field as long as the pilot is
// told so, which is better than refusing an approach the console may clear.
func TestWithNoReportTheVisualIsClearedWithWeatherNotAvailable(t *testing.T) {
	h := checkedIn(t, approach.Dependencies{Airports: airports(), Stations: stations()},
		judgementStub{Intent: "field_in_sight", Confidence: 0.95})

	result, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, weather not available, cleared visual approach runway two five.",
		result.Transmission.Text)
}

func TestAFieldBelowVFRRefusesTheVisualAndSaysWhy(t *testing.T) {
	h := checkedIn(t, approach.Dependencies{
		Airports: airports(), Stations: stations(), Weather: marginal(),
	}, judgementStub{Intent: "field_in_sight", Confidence: 0.95})

	result, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable visual approach, Ottawa ceiling seven hundred, "+
		"visibility two miles.", result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Approach)
}

func TestAnOldReportIsNotTheWeatherAtTheField(t *testing.T) {
	stale := marginal()
	h := checkedIn(t, approach.Dependencies{
		Airports: airports(), Stations: stations(),
		Weather: contract.WeatherFunc(func(ctx context.Context, station string) (contract.Observation, bool, error) {
			observation, found, err := stale.Observed(ctx, station)
			observation.ObservedAt = observedAt.Add(-3 * time.Hour)
			return observation, found, err
		}),
	}, judgementStub{Intent: "field_in_sight", Confidence: 0.95})

	result, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "weather not available",
		"an hours-old report is not what the field is doing now")
}

func TestWithoutARunwayTheVisualIsNotIssued(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "8000"}},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}
	h := working(t, approach.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: vfr(),
	})
	h.World(out(15, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, with you at eight thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say landing runway.", result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Approach)
}

// Assigning a descent means knowing the lowest safe altitude, and nothing here
// holds one.
func TestADescentRequestGetsTheApproachInstead(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "descent_request", Confidence: 0.93,
		Slots: map[string]string{"altitude_ft": "4000"}})

	result, err := h.Pilot(context.Background(), "request four thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable lower, report Ottawa in sight.", result.Transmission.Text)
}

func TestOnceClearedForTheApproachComingDownIsTheirs(t *testing.T) {
	h := arriving(t,
		judgementStub{Intent: "field_in_sight", Confidence: 0.95},
		judgementStub{Intent: "descent_request", Confidence: 0.93},
	)
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request lower")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
}

func TestACorrectReadbackIsAcknowledgedBySayingNothing(t *testing.T) {
	h := arriving(t,
		judgementStub{Intent: "field_in_sight", Confidence: 0.95},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	)
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "cleared visual approach runway two five")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "approach_readback_correct", result.NoActionReason)
	assert.True(t, approachState(t, h).Approach.ReadBack)
}

func TestTheWrongRunwayReadBackIsCorrected(t *testing.T) {
	h := arrivingSaying(t, readBackWrongly("runway", "25", "07"),
		judgementStub{Intent: "field_in_sight", Confidence: 0.95},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "07"}},
	)
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "cleared visual approach runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative. cleared visual approach runway two five.",
		result.Transmission.Text)
	assert.False(t, approachState(t, h).Approach.ReadBack)
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftAlone(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: approachState(t, h).Approach.ID, Delivered: true})
	require.NoError(t, err)

	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).TimerID(context.Background(), approachState(t, h).Approach.ID+":readback", "approach.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify readback. cleared visual approach")
	}

	result, err := h.Advance(readbackWindow).TimerID(context.Background(), approachState(t, h).Approach.ID+":readback", "approach.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "approach_readback_unacknowledged", result.NoActionReason)
}

func TestAnApproachClearanceTheAircraftNeverHeardIsWithdrawn(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	issued := approachState(t, h).Approach.ID

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "approach_clearance_not_delivered", result.NoActionReason)
	assert.Nil(t, approachState(t, h).Approach, "they are not cleared for anything")
}

func TestTheArrivalIsHandedToTowerInsideTenMiles(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}})
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "cleared visual approach runway two five")
	require.NoError(t, err)

	stillOut, err := h.World(out(14, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, stillOut.Transmission, "fourteen miles is still this position's aircraft")

	result, err := h.World(out(8, 45, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Tower one one eight point eight.", result.Transmission.Text)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "approach.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleTower, result.Coordination[0].To)
	assert.NotEmpty(t, result.Coordination[0].StationID, "the position the pilot was told to contact")
	assert.Equal(t, string(contract.RoleTower), approachState(t, h).HandedTo)
}

// An aircraft this position has not cleared for an approach is still its own.
func TestAnArrivalNotYetClearedIsNotHandedOff(t *testing.T) {
	h := arriving(t)

	result, err := h.World(out(8, 45, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, approachState(t, h).HandedTo)
}

func TestTrafficIsCalledWithClockPositionAndDistance(t *testing.T) {
	h := arriving(t)
	// Twelve hundred feet above: separated (FAA JO 7110.65 4-5-1), and still traffic
	// worth telling the pilot about (2-1-21).
	world := alongside(out(15, 45, 8000), "track-a", 240, 2, 9200)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "traffic,")
	assert.Contains(t, result.Transmission.Text, "two miles, niner thousand two hundred, C172.")
	state := approachState(t, h)
	assert.True(t, state.Called("track-a"))
}

func TestNothingHappensOutThereBeforeTheAircraftIsIdentified(t *testing.T) {
	h := ottawa(t, judging("unknown", 0.9, nil))
	world := alongside(out(15, 45, 8000), "track-a", 240, 2, 8200)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "approach_has_not_identified_this_aircraft", result.NoActionReason)
}

// A handoff's runway is whatever the sending controller was talking about, so
// this controller records the message and still asks the pilot where they are
// landing.
func TestAHandoffIsRecordedWithoutTakingItsRunway(t *testing.T) {
	h := ottawa(t, judging("unknown", 0.9, nil))
	payload, err := json.Marshal(map[string]any{"runway": "07", "callsign": "TEST123"})
	require.NoError(t, err)

	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleApproach,
		Payload: payload,
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "approach_departure_expected", result.NoActionReason)

	state := approachState(t, h)
	assert.Empty(t, state.Runway, "the runway it took off from is not the one it is landing on")
	assert.Equal(t, "CYOW", state.Transit, "a departure position hands on nothing but departures")
	assert.Equal(t, "departure.handoff", state.LastCoordination)
}

func TestFailedJudgementIdentifiesNobodyAndClearsNobody(t *testing.T) {
	h := ottawa(t, contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, &assertError{}
		}))
	h.World(out(15, 45, 8000))

	result, err := h.Pilot(context.Background(), "approach, uh, we're with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)

	state := approachState(t, h)
	assert.False(t, state.Identified)
	assert.Nil(t, state.Approach)
}

func TestDuplicateInputDoesNotRepeatApproachEffects(t *testing.T) {
	calls := 0
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"check_in","confidence":0.95,"slots":{"altitude_ft":"8000","runway":"25"}}`,
		}, nil
	})
	h := ottawa(t, language)
	h.World(out(15, 45, 8000))

	input := contract.Input{
		EventID: "same-turn", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: approachChannel},
		Station:    contract.StationView{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: approachChannel},
		World:      out(15, 45, 8000),
		Transcript: &contract.Transcript{Text: "with you at eight thousand", Confidence: 1, TurnID: "same-turn"},
	}
	first, second, err := h.Twice(context.Background(), input)
	require.NoError(t, err)

	scenario.AssertRepeated(t, first, second)
	assert.Equal(t, 1, calls, "a replayed turn must not rerun policy")
}

func TestApproachStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := approach.New(approach.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "tower.clearance_issued", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Approach must refuse to reduce another controller's event")
}

type assertError struct{}

func (*assertError) Error() string { return "model unavailable" }

// The approach clearance this console could not issue until the procedures were
// decoded. Nothing here is a judgement: the field publishes the ILS to 07 or it
// does not.
func TestAPublishedApproachIsCleared(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "07"}})

	result, err := h.Pilot(context.Background(), "request the ILS runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.Equal(t, "TEST123, cleared ILS runway zero seven approach.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)

	state := approachState(t, h)
	require.NotNil(t, state.Approach)
	assert.Equal(t, "I07", state.Approach.Ident)
	assert.Equal(t, "ils", state.Approach.Kind)
}

// A pilot who asks for an approach without saying which, to a runway with no
// ILS, gets the one the runway has.
func TestAnApproachRequestWithNoKindTakesWhatTheRunwayHas(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.93,
		Slots: map[string]string{"runway": "25"}})

	result, err := h.Pilot(context.Background(), "request the approach")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared RNAV Zulu runway two five approach.", result.Transmission.Text)
	assert.Equal(t, "R25-Z", approachState(t, h).Approach.Ident)
}

// An approach the field does not publish is not one to name at a pilot, and
// telling them what it does publish saves them guessing.
func TestAnApproachTheFieldDoesNotPublishIsRefusedWithWhatItHas(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "25"}})

	result, err := h.Pilot(context.Background(), "request the ILS runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable ILS runway two five, RNAV Zulu approach available.",
		result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Approach)
}

func TestARunwayWithNoPublishedApproachSaysSo(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "rnav", "runway": "14"}})

	result, err := h.Pilot(context.Background(), "request the RNAV one four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, no published approach to runway one four at Ottawa.",
		result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Approach)
}

// The visual is still the one that needs the weather and the pilot's eyes; an
// instrument approach needs neither.
func TestAnInstrumentApproachDoesNotWaitForTheFieldInSight(t *testing.T) {
	h := checkedIn(t, approach.Dependencies{
		Airports: airports(), Stations: stations(), Weather: marginal(),
	}, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "07"}})

	result, err := h.Pilot(context.Background(), "request the ILS zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared ILS runway zero seven approach.", result.Transmission.Text)
	assert.False(t, approachState(t, h).FieldInSight)
}

// Cleared for the approach and asking for a level: the level to hold until
// established, read back. Flown into CYUL, "request three thousand" was
// answered "roger", and "descend and maintain three thousand" was then checked
// against the ILS clearance and told "negative".
func TestALevelAskedForOnTheApproachIsAssignedAndReadBack(t *testing.T) {
	h := checkedIn(t, approach.Dependencies{
		Airports: airports(), Stations: stations(), Weather: marginal(),
	},
		judgementStub{Intent: "approach_request", Confidence: 0.95,
			Slots: map[string]string{"approach": "ils", "runway": "07"}},
		judgementStub{Intent: "descent_request", Confidence: 0.95,
			Slots: map[string]string{"altitude_ft": "3000"}},
		judgementStub{Intent: "readback", Confidence: 0.95,
			Slots: map[string]string{"altitude_ft": "3000"}},
	)
	cleared, err := h.Pilot(context.Background(), "request the ILS zero seven")
	require.NoError(t, err)
	require.Contains(t, cleared.Transmission.Text, "cleared ILS")

	assigned, err := h.Pilot(context.Background(), "request three thousand")
	require.NoError(t, err)
	require.NotNil(t, assigned.Transmission)
	assert.Equal(t, "TEST123, descend and maintain three thousand until established on the localizer.",
		assigned.Transmission.Text)
	assert.True(t, assigned.Transmission.RequiresReadback)

	read, err := h.Pilot(context.Background(), "descend and maintain three thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, read.Transmission, "a correct readback of the altitude is not answered 'negative'")
	assert.Equal(t, "approach_altitude_read_back", read.NoActionReason)
}

// A runway asked for without an approach named gets the ILS where the runway
// has one, whatever order the data lists its procedures in.
func TestARunwayRequestGetsItsILS(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.93,
		Slots: map[string]string{"runway": "07"}})

	result, err := h.Pilot(context.Background(), "request runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared ILS runway zero seven approach.", result.Transmission.Text)
}

// Identified once is identified. At CYUL "requests runway 06L" to an Approach
// that already had the aircraft was answered "radar contact" a second time,
// and the runway the pilot wanted was never mentioned.
func TestASecondCallNamingARunwayIsTheRunwayRequest(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "check_in", Confidence: 0.9,
		Slots: map[string]string{"runway": "07"}})

	result, err := h.Pilot(context.Background(), "approach, test one two three, requests runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "radar contact")
	assert.Equal(t, "TEST123, cleared ILS runway zero seven approach.", result.Transmission.Text)
}

func TestASecondCheckInIsNotIdentifiedAgain(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "check_in", Confidence: 0.9,
		Slots: map[string]string{"altitude_ft": "6000"}})

	result, err := h.Pilot(context.Background(), "approach, test one two three, six thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
}

// An aircraft on the ground is Tower's and Ground's to talk about, not a
// radar position's: into Santa Ana an arrival at 1,300 feet on final was
// called "traffic, twelve o'clock, three miles, on the ground, A319" and then
// a C172, because a surface track's altitude is the field's elevation and
// within the advisory's band of an aircraft low on final.
func TestTrafficOnTheGroundIsNotCalled(t *testing.T) {
	h := arriving(t)
	world := alongside(out(15, 45, 1300), "track-a", 240, 2, 300)
	world.Tracks[0].OnGround = true

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "on the ground")
	}
	state := approachState(t, h)
	assert.False(t, state.Called("track-a"))
}
