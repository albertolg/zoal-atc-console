package oceanic_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	gander         contract.FrequencyHz = 8831000
	shanwick       contract.FrequencyHz = 8879000
	readbackWindow                      = 30 * time.Second
)

// Gander owns the western half of the ocean here and Shanwick the eastern,
// which is the boundary every decision below is made against.
func areas() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
		if longitude > -30 {
			return contract.StationView{
				ID: "EGGX_OCEANIC", Facility: "EGGX", Name: "Shanwick Oceanic",
				Role: contract.RoleOceanic, FrequencyHz: shanwick,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic",
			Role: contract.RoleOceanic, FrequencyHz: gander,
		}, true, nil
	})
}

// overWater puts the aircraft somewhere in the North Atlantic at a level.
func overWater(longitude, altitudeFt float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 51, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt,
		HeadingDeg: 90, GroundspeedKts: 480,
	}}
}

// judgementStub is one transmission as this role's judge reads it.
type judgementStub = scenario.Judgement

func judging(kind string, confidence float64, slots map[string]string) contract.LanguageModel {
	return scenario.Judging(kind, confidence, slots)
}

type speaking struct {
	turns []judgementStub
	spoke int
	// readback is what the shared readback check concludes for this scenario.
	// Unset means the pilot read it back correctly.
	readback readbackVerdict
}

func (s *speaking) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	return scenario.ReplyInTurn(request, s.turns, &s.spoke, s.readback)
}

func working(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h, err := scenarioFor(oceanic.Dependencies{Model: model, Airspace: areas()})
	require.NoError(t, err)
	return h
}

// scenarioFor is Gander Oceanic working an aircraft at 45°W, with these ports.
func scenarioFor(deps oceanic.Dependencies) (*scenario.Harness, error) {
	h, err := scenario.New(oceanic.New(deps))
	if err != nil {
		return nil, err
	}
	h.Station(contract.StationView{
		ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic", FrequencyHz: gander,
	})
	h.Tune(gander).World(overWater(-45, 35000))
	return h, nil
}

func oceanicState(t *testing.T, h *scenario.Harness) oceanic.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state oceanic.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

func TestRadioCheckRunsEntireOceanicSlice(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))

	result, err := h.Pilot(context.Background(), "gander, how do you read")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleOceanic, result.Transmission.Role)
	assert.Equal(t, "TEST123, readability five.", result.Transmission.Text)
}

// The ordinary transmission out here, and the whole of what a procedural
// controller knows between one report and the next.
func TestAPositionReportIsAcknowledgedAndTheNextOneAskedFor(t *testing.T) {
	h := working(t, judging("position_report", 0.95, map[string]string{
		"altitude_ft": "35000", "next_fix": "five two north four zero west",
	}))

	result, err := h.Pilot(context.Background(),
		"gander, position five one north five zero west, flight level three five zero, "+
			"estimating five two north four zero west")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, position report received, "+
		"report five two north four zero west.", result.Transmission.Text)

	state := oceanicState(t, h)
	assert.Equal(t, uint64(1), state.Reports)
	assert.Equal(t, 35000, state.ReportedAltitudeFt)
	assert.Equal(t, "five two north four zero west", state.NextFix)
}

// The one check a real oceanic controller cannot make: the simulator says where
// the aircraft actually is.
func TestALevelThatDoesNotMatchTheAircraftIsQueried(t *testing.T) {
	h := working(t, judging("position_report", 0.95, map[string]string{"altitude_ft": "35000"}))
	h.World(overWater(-45, 33000))

	result, err := h.Pilot(context.Background(), "position report, flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, verify level, showing flight level three three zero.",
		result.Transmission.Text)
	assert.True(t, oceanicState(t, h).AltitudeQueried)
}

func TestALevelWithinToleranceIsNotQueried(t *testing.T) {
	h := working(t, judging("position_report", 0.95, map[string]string{"altitude_ft": "35000"}))
	h.World(overWater(-45, 34600))

	result, err := h.Pilot(context.Background(), "position report, flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "position report received")
}

func TestTheSameMismatchIsQueriedOnceOnly(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "position_report", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
		{Intent: "position_report", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
	}}
	h := working(t, model)
	h.World(overWater(-45, 33000))
	_, err := h.Pilot(context.Background(), "flight level three five zero")
	require.NoError(t, err)

	// The pilot reports again without changing anything, and is not asked twice
	// in a row about it.
	h.World(overWater(-44, 33000))
	result, err := h.Pilot(context.Background(), "flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "position report received")
}

func TestALevelInsideThisAreaIsAssigned(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))

	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.Equal(t, "TEST123, climb and maintain flight level three seven zero.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Equal(t, 37000, oceanicState(t, h).Assigned.AltitudeFt)
}

func TestACorrectReadbackIsAcknowledgedBySayingNothing(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "level_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "37000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
	}}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain flight level three seven zero")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "oceanic_readback_correct", result.NoActionReason)
	assert.True(t, oceanicState(t, h).Assigned.ReadBack)
}

func TestTheWrongLevelReadBackIsCorrected(t *testing.T) {
	model := &speaking{readback: readBackWrongly("altitude", "37000", "39000"), turns: []judgementStub{
		{Intent: "level_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "37000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "39000"}},
	}}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain flight level three niner zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain flight level three seven zero.",
		result.Transmission.Text)
	assert.False(t, oceanicState(t, h).Assigned.ReadBack)
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftAlone(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: oceanicState(t, h).Assigned.ID, Delivered: true})
	require.NoError(t, err)

	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).Timer(context.Background(), "oceanic.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify readback. climb and maintain")
	}

	result, err := h.Advance(readbackWindow).Timer(context.Background(), "oceanic.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "oceanic_readback_unacknowledged", result.NoActionReason)
}

// With no radar, a level the pilot never heard is a level nobody would notice
// them not flying.
func TestALevelTheAircraftNeverHeardIsWithdrawn(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	issued := oceanicState(t, h).Assigned.ID

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "oceanic_level_not_delivered", result.NoActionReason)
	assert.Nil(t, oceanicState(t, h).Assigned)
}

// crossesFrom flies an aircraft from a longitude still this area's into the
// next, and is what it is told there.
func crossesFrom(t *testing.T, h *scenario.Harness, longitude float64) atcruntime.Result {
	t.Helper()
	stillHere, err := h.World(overWater(longitude, 35000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, stillHere.Transmission)
	assert.Equal(t, "oceanic_aircraft_still_in_this_area", stillHere.NoActionReason)

	beyond, err := h.World(overWater(-20, 35000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, beyond.Transmission)
	return beyond
}

func TestCrossingIntoTheNextAreaHandsTheAircraftOn(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))

	result := crossesFrom(t, h, -40)
	assert.Equal(t, "TEST123, contact Shanwick Oceanic eight point eight seven niner.",
		result.Transmission.Text)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "oceanic.handoff", result.Coordination[0].Kind)
	assert.Equal(t, string(contract.RoleOceanic), oceanicState(t, h).HandedTo)
}

// An aircraft crossing a coast has usually changed frequency before anybody
// says so, and the record still has to move.
func TestTheHandoffIsRecordedEvenWhenNobodyIsListening(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	h.Tune(shanwick)

	result, err := h.World(overWater(-20, 35000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_oceanic_frequency", result.NoActionReason)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, string(contract.RoleOceanic), oceanicState(t, h).HandedTo)
}

func TestFailedJudgementAssignsNobodyALevel(t *testing.T) {
	h := working(t, contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, fmt.Errorf("model unavailable")
		}))

	result, err := h.Pilot(context.Background(), "gander, position, uh, somewhere")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, oceanicState(t, h).Assigned)
}

func TestOceanicStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := oceanic.New(oceanic.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "center.altitude_issued", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Oceanic must refuse to reduce another controller's event")
}
