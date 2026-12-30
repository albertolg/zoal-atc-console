package center_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	centreChannel   contract.FrequencyHz = 132850000
	terminalChannel contract.FrequencyHz = 128175000
	readbackWindow                       = 20 * time.Second
)

// airspace gives Montreal the sky above twelve thousand feet east of 80°W, with
// the terminal controller below it and Toronto to the west.
func airspace() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		if longitude < -80 {
			return contract.StationView{
				ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
				Role: contract.RoleCenter, FrequencyHz: 133400000,
			}, true, nil
		}
		if altitudeFt <= 12000 {
			return contract.StationView{
				ID: "CYOW_TRACON", Facility: "CYOW", Name: "OTTAWA TERMINAL",
				Role: contract.RoleApproach, FrequencyHz: terminalChannel,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// flying puts the aircraft somewhere over Montreal's airspace on a course.
func flying(longitude, altitudeFt, courseDeg float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 45.5, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt,
		HeadingDeg: courseDeg, GroundspeedKts: 440,
	}}
}

func alongside(view contract.WorldView, id string, bearingDeg, miles, altitudeFt float64) contract.WorldView {
	return scenario.Alongside(view, id, "B738", bearingDeg, miles, altitudeFt)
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

// flown is the time between two positions a test puts an aircraft at, long
// enough for the pilot to have read back what they were told.
const flown = 2 * time.Minute

func working(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{Model: model, Airspace: airspace()}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	return h
}

func centerState(t *testing.T, h *scenario.Harness) center.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state center.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

// identified runs the check-in.
func identified(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	return identifiedSaying(t, readbackVerdict{}, next...)
}

// identifiedSaying is identified for a scenario about a readback the shared
// check did not accept.
func identifiedSaying(t *testing.T, verdict readbackVerdict, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{readback: verdict, turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"},
	}}, next...)}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	return h
}

func TestCheckInInsideThisAirspaceIsIdentified(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}))

	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact.", result.Transmission.Text)

	state := centerState(t, h)
	assert.True(t, state.Identified)
	assert.Equal(t, 23000, state.ReportedAltitudeFt)
}

// An aircraft on the ground is not identified, even when its call is judged a
// check-in.
func TestAnAircraftOnTheGroundIsNotIdentified(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"airport": "KDEN"}))
	parked := flying(-74, 6600, 62)
	parked.Ownship.OnGround = true
	parked.Ownship.GroundspeedKts = 0

	result, err := h.World(parked).Pilot(context.Background(), "IFR clearance to KDEN")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
	assert.False(t, centerState(t, h).Identified)
}

// An aircraft calling a centre whose airspace it is not in is told who owns the
// airspace it is in, rather than being identified here.
func TestAnAircraftInSomebodyElsesAirspaceIsSentToThem(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "23000"}))
	h.World(flying(-85, 23000, 270))

	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Toronto Center one three three point four.",
		result.Transmission.Text)
	assert.False(t, centerState(t, h).Identified)
}

func TestALevelInsideThisAirspaceIsAssigned(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})

	result, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.Equal(t, "TEST123, climb and maintain flight level three five zero.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Equal(t, 35000, centerState(t, h).Assigned.AltitudeFt)
}

// FAA JO 7110.65 4-5-2: odd thousands eastbound, even westbound. An eastbound
// aircraft asking for an even level is given the nearest right level that is
// still a climb (4-3-2e).
func TestAWrongDirectionLevelIsGivenTheNearestRightOne(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "34000"},
	})

	result, err := h.Pilot(context.Background(), "request flight level three four zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable flight level three four zero, wrong direction altitude, "+
		"climb and maintain flight level three three zero.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 33000, centerState(t, h).Assigned.AltitudeFt)
}

// Where the right level short of the request is where the aircraft already is,
// it is given the one beyond.
func TestAWrongDirectionLevelOneAboveIsGivenTheLevelBeyond(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "36000"},
	})
	h.World(flying(-74, 35000, 90))

	result, err := h.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable flight level three six zero, wrong direction altitude, "+
		"climb and maintain flight level three seven zero.", result.Transmission.Text)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 37000, centerState(t, h).Assigned.AltitudeFt)
}

func TestTheSameLevelWestboundIsCorrect(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "33000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "34000"}},
	}}
	h := working(t, model)
	h.World(flying(-74, 33000, 270))
	_, err := h.Pilot(context.Background(), "center, flight level three three zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level three four zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three four zero.",
		result.Transmission.Text)
}

// The rule is written on magnetic course and the console knows only true, so
// near due north it is not applied at all rather than applied wrongly.
func TestNearDueNorthTheDirectionRuleIsNotApplied(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "34000"}},
	}}
	h := working(t, model)
	h.World(flying(-74, 23000, 5))
	_, err := h.Pilot(context.Background(), "center, flight level two three zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level three four zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three four zero")
}

// A request for a level in another controller's airspace is given as far as
// this position's own goes, naming who has the rest (FAA JO 7110.65 4-3-2e).
// Ottawa Terminal owns twelve thousand and below, so Center gives thirteen, the
// right level eastbound.
func TestALevelInSomebodyElsesAirspaceIsGivenAsFarAsThisOneGoes(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "9000"},
	})

	result, err := h.Pilot(context.Background(), "request niner thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, descend and maintain one three thousand, expect lower from Ottawa Terminal.",
		result.Transmission.Text)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 13000, centerState(t, h).Assigned.AltitudeFt)
}

// With no level of this position's own between the aircraft and the request, it
// is refused, naming whose airspace it is.
func TestALevelInSomebodyElsesAirspaceWithNothingBetweenIsRefusedWithTheirName(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "9000"},
	})
	h.World(flying(-74, 13300, 90))

	result, err := h.Pilot(context.Background(), "request niner thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, expect it from Ottawa Terminal.", result.Transmission.Text)
	assert.Nil(t, centerState(t, h).Assigned)
}

// A centre whose airspace stops below the level asked for climbs the aircraft
// to its own top and says who gives the rest. A bare refusal would leave the
// pilot nothing to fly.
func TestAClimbIntoACentreAboveIsGivenToThisOnesTop(t *testing.T) {
	stacked := contract.AirspaceFunc(func(ctx context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		if altitudeFt > 29000 {
			return contract.StationView{
				ID: "CZWG_CTR", Facility: "CZWG", Name: "WINNIPEG",
				Role: contract.RoleCenter, FrequencyHz: 134100000,
			}, true, nil
		}
		return airspace().Controller(ctx, latitude, longitude, altitudeFt)
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
	}}
	h, err := scenario.New(center.New(center.Dependencies{Model: model, Airspace: stacked}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))
	_, err = h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level two niner zero, expect higher from Winnipeg Center.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 29000, centerState(t, h).Assigned.AltitudeFt)
}

func TestACorrectReadbackIsAcknowledgedBySayingNothing(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
	)
	_, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain flight level three five zero")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_readback_correct", result.NoActionReason)
	assert.True(t, centerState(t, h).Assigned.ReadBack)
}

func TestTheWrongLevelReadBackIsCorrected(t *testing.T) {
	h := identifiedSaying(t, readBackWrongly("altitude", "35000", "37000"),
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
	)
	_, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "climb and maintain flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain flight level three five zero.",
		result.Transmission.Text)
	assert.False(t, centerState(t, h).Assigned.ReadBack)
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftAlone(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})
	_, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: centerState(t, h).Assigned.ID, Delivered: true})
	require.NoError(t, err)

	clock := contract.ReadbackTimerID(centerState(t, h).Assigned.ID)
	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).TimerID(context.Background(), clock, "center.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify readback. climb and maintain")
		require.NoError(t, h.Played(context.Background()))
	}

	result, err := h.Advance(readbackWindow).TimerID(context.Background(), clock, "center.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_readback_unacknowledged", result.NoActionReason)
}

func TestALevelTheAircraftNeverHeardIsWithdrawn(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})
	_, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	issued := centerState(t, h).Assigned.ID

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "center_altitude_not_delivered", result.NoActionReason)
	assert.Nil(t, centerState(t, h).Assigned)
}

func TestLeavingTheAirspaceHandsTheAircraftOn(t *testing.T) {
	h := identified(t)

	result, err := h.World(flying(-85, 23000, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Toronto Center one three three point four.",
		result.Transmission.Text)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "center.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)
	assert.NotEmpty(t, result.Coordination[0].StationID,
		"names the position, so a call on its channel reaches that one")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo)
}

// Descending into the terminal area is leaving this airspace too.
func TestDescendingIntoTheTerminalAreaHandsTheAircraftToApproach(t *testing.T) {
	h := identified(t)

	result, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ottawa Terminal one two eight point one seven five.",
		result.Transmission.Text)
	assert.Equal(t, string(contract.RoleApproach), centerState(t, h).HandedTo)
}

func TestTrafficIsCalledWithClockPositionAndDistance(t *testing.T) {
	h := identified(t)
	// Fifteen hundred feet above: separated (FAA JO 7110.65 4-5-1), and still
	// traffic worth telling the pilot about (2-1-21).
	world := alongside(flying(-74, 23000, 90), "track-a", 120, 6, 24500)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "traffic,")
	assert.Contains(t, result.Transmission.Text, "flight level two four five, B738.")
}

func TestNothingHappensOutThereBeforeTheAircraftIsIdentified(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	world := alongside(flying(-74, 23000, 90), "track-a", 120, 6, 23500)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_has_not_identified_this_aircraft", result.NoActionReason)
}

func TestFailedJudgementAssignsNobodyALevel(t *testing.T) {
	h := working(t, contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, fmt.Errorf("model unavailable")
		}))

	result, err := h.Pilot(context.Background(), "center, uh, we'd like higher")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, centerState(t, h).Assigned)
}

func TestCenterStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := center.New(center.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "approach.approach_cleared", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Center must refuse to reduce another controller's event")
}

// A model may write a slot as a JSON number instead of a string. The judgement
// still holds what the pilot said, so it is not refused.
func TestACheckInWhoseLevelTheModelWroteAsANumberIsHeard(t *testing.T) {
	model := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{RequestID: request.ID, Task: request.Task,
			Text:        `{"intent":"check_in","confidence":0.95,"slots":{"altitude_ft":23000}}`,
			CompletedAt: time.Now()}, nil
	})
	h := working(t, model)
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "say again")
	assert.True(t, centerState(t, h).Identified)
}

// "Montreal center, flight level two three zero, request flight level three
// five zero" was climbed and never told it was identified (#1317).
func TestAFirstCallAskingForALevelIsIdentifiedAndAnsweredTogether(t *testing.T) {
	h := working(t, judging("altitude_request", 0.94, map[string]string{"altitude_ft": "35000"}))

	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero, request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact, climb and maintain flight level three five zero.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.NotEmpty(t, result.Transmission.Elements)
	assert.Equal(t, contract.ElementIdentified, result.Transmission.Elements[0].Kind)

	state := centerState(t, h)
	assert.True(t, state.Identified)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 35000, state.Assigned.AltitudeFt)
	assert.NotContains(t, state.Assigned.Text, "radar contact", "said again, the level is the level alone")
}

// Asked again once identified, it is the request alone.
func TestALevelAskedForAfterTheFirstCallIsNotIdentifiedAgain(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})
	result, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "radar contact")
}

// Said to nobody, the identification does not stand as heard: it is kept as
// unheard, and "radar contact" is said again (answerAgain).
func TestAnIdentificationSaidWithAnAnswerNobodyHeardIsKeptAsUnheard(t *testing.T) {
	h := working(t, judging("altitude_request", 0.94, map[string]string{"altitude_ft": "35000"}))
	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero, request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: result.Transmission.ID, Reason: "aircraft_not_listening_on_frequency",
	})
	require.NoError(t, err)
	contact := centerState(t, h).Contact
	require.NotNil(t, contact, "still owed to the pilot")
	assert.True(t, contact.Unheard)
}
