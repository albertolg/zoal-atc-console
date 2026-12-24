package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// clearedForTakeoff runs the request half of a departure, so the scenarios
// below start where an aircraft holding a runway starts.
func clearedForTakeoff(t *testing.T, next ...judgementStub) (*scenario.Harness, *authority, tower.Clearance) {
	t.Helper()
	return clearedForTakeoffSaying(t, readbackVerdict{}, next...)
}

// clearedForTakeoffSaying is clearedForTakeoff for a scenario about a readback
// the shared check did not accept.
func clearedForTakeoffSaying(t *testing.T, verdict readbackVerdict, next ...judgementStub) (*scenario.Harness, *authority, tower.Clearance) {
	t.Helper()
	model := &speaking{readback: verdict, turns: append([]judgementStub{{
		Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"},
	}}, next...)}
	h, runways := ottawa(t, model)
	h.World(at("holdshort25", true))
	_, err := h.Pilot(context.Background(), "holding short two five, ready for departure")
	require.NoError(t, err)
	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	return h, runways, *state.Clearance
}

func clearedToLand(t *testing.T, next ...judgementStub) (*scenario.Harness, *authority, tower.Clearance) {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"},
	}}, next...)}
	h, runways := ottawa(t, model)
	h.World(at("fivemile25", false))
	_, err := h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)
	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	return h, runways, *state.Clearance
}

// A correct readback is answered with silence, which is what a tower frequency
// sounds like.
func TestACorrectReadbackIsAcknowledgedBySayingNothing(t *testing.T) {
	h, _, clearance := clearedForTakeoff(t, judgementStub{
		Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"},
	})

	result, err := h.Pilot(context.Background(), "runway two five cleared for takeoff, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_readback_correct", result.NoActionReason)
	require.Len(t, result.Timers, 1)
	assert.True(t, result.Timers[0].Cancel)

	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.ReadBack)
	assert.Equal(t, clearance.ID, state.Clearance.ID)
}

func TestReadingBackTheWrongRunwayReissuesTheClearance(t *testing.T) {
	h, _, clearance := clearedForTakeoffSaying(t, readBackWrongly("runway", "25", "14"), judgementStub{
		Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "14"},
	})

	result, err := h.Pilot(context.Background(), "runway one four cleared for takeoff")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.Equal(t, "TEST123, negative. runway two five, wind two five zero at eight, "+
		"cleared for takeoff.", result.Transmission.Text)

	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.False(t, state.Clearance.ReadBack)
	assert.NotEqual(t, clearance.ID, state.Clearance.ID, "the reissue is its own transmission")
	assert.Equal(t, clearance.Text, state.Clearance.Text, "and the same clearance")
}

func TestOverdueReadbackIsAskedAboutTwiceAndThenLeftStanding(t *testing.T) {
	h, _, clearance := clearedForTakeoff(t)
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: clearance.ID, Delivered: true})
	require.NoError(t, err)

	for reminder := 1; reminder <= 2; reminder++ {
		result, err := h.Advance(readbackWindow).Timer(context.Background(), "tower.readback_overdue")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "reminder %d", reminder)
		assert.Contains(t, result.Transmission.Text, "verify readback. runway two five")
	}

	result, err := h.Advance(readbackWindow).Timer(context.Background(), "tower.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_readback_unacknowledged", result.NoActionReason)
	assert.Equal(t, clearance.ID, towerState(t, h).Clearance.ID, "the clearance still stands")
}

// A clearance the pilot never heard was never issued, and the runway goes back
// with it — otherwise the field stops working while nobody is on the pavement.
func TestAClearanceTheAircraftNeverHeardGivesTheRunwayBack(t *testing.T) {
	h, runways, clearance := clearedForTakeoff(t)
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_clearance_not_delivered", result.NoActionReason)

	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway was held for a clearance nobody received")

	state := towerState(t, h)
	assert.Nil(t, state.Clearance)
	assert.Empty(t, state.HoldsPavement)
}

func TestADeliveredClearanceKeepsTheRunway(t *testing.T) {
	h, runways, clearance := clearedForTakeoff(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "tower_clearance_delivered", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
	assert.True(t, towerState(t, h).Clearance.Heard)
}

func TestAnAirborneDepartureGivesTheRunwayBackAndGoesToDeparture(t *testing.T) {
	h, runways, _ := clearedForTakeoff(t)

	result, err := h.World(at("threshold25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Departure one two eight point one seven five.",
		result.Transmission.Text)

	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)

	state := towerState(t, h)
	assert.Empty(t, state.HoldsPavement)
	assert.Equal(t, string(contract.RoleDeparture), state.HandedTo)
	assert.Nil(t, state.Clearance)

	effect := coordinated(t, result.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleDeparture, effect.To)
}

func TestADepartureStillOnTheGroundKeepsTheRunway(t *testing.T) {
	h, runways, _ := clearedForTakeoff(t)

	result, err := h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_departure_still_on_the_ground", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}

// rollsOutAndVacates takes a landed aircraft along the runway, where Tower says
// nothing, and clear of it, where Tower sends it to Ground.
func rollsOutAndVacates(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	rolling, err := h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, rolling.Transmission)
	assert.Equal(t, "tower_arrival_rolling_out", rolling.NoActionReason)

	vacated, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, vacated.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", vacated.Transmission.Text)
	return vacated
}

func TestAnArrivalThatHasVacatedGoesToGround(t *testing.T) {
	h, runways, _ := clearedToLand(t)

	rollsOutAndVacates(t, h)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
}

// The pilot's own report gets the runway back sooner than surveillance would.
func TestThePilotReportingClearGivesTheRunwayBack(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{
		Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"position": "bravo"},
	})

	result, err := h.World(at("onrunway", true)).Pilot(context.Background(), "clear of the runway at bravo")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
}

// An aircraft on short final to a runway that is not clear gets the one
// transmission on this frequency that cannot wait.
func TestAnOccupiedRunwayOnShortFinalIsAGoAround(t *testing.T) {
	h, runways, _ := clearedToLand(t)

	result, err := h.World(withTraffic(at("shortfinal25", false), "onrunway", "GABCD")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category)
	assert.Equal(t, "TEST123, go around, traffic on the runway. Go around.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)

	state := towerState(t, h)
	assert.True(t, state.GoAroundIssued)
	assert.Nil(t, state.Clearance)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the aircraft going around is not landing on that runway")
}

func TestAnArrivalFurtherOutIsLeftAlone(t *testing.T) {
	h, _, _ := clearedToLand(t)

	result, err := h.World(withTraffic(at("fivemile25", false), "onrunway", "GABCD")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "five miles out is a wait, not a go-around")
	assert.Equal(t, "tower_arrival_still_inbound", result.NoActionReason)
}

func TestAGoAroundIsIssuedOnceAndNotOnEveryReport(t *testing.T) {
	h, _, _ := clearedToLand(t)
	world := withTraffic(at("shortfinal25", false), "onrunway", "GABCD")

	first, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "tower_holds_no_runway_for_this_aircraft", again.NoActionReason)
}

func TestAPilotsOwnGoAroundReleasesTheRunway(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{Intent: "going_around", Confidence: 0.95})

	result, err := h.World(at("shortfinal25", false)).Pilot(context.Background(), "going around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, fly runway heading, contact Approach one two eight point one seven five.",
		result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
	assert.Nil(t, towerState(t, h).Clearance)
	handed := coordinated(t, result.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleApproach, handed.To)
}

// An arrival Approach cleared for an instrument approach flies its published
// missed approach, which the clearance already authorised (FAA JO 7110.65
// 4-8-9), and goes back to Approach. Into Chicago a go-around was answered
// "roger" and nothing else (T30).
func TestAnInstrumentArrivalGoingAroundFliesThePublishedMissedApproach(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"}},
		{Intent: "going_around", Confidence: 0.95},
	}}
	h, _ := ottawa(t, model)
	payload, _ := json.Marshal(map[string]string{"runway": "25", "callsign": "TEST123", "approach": "ils"})
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "approach.handoff", From: contract.RoleApproach, To: contract.RoleTower, Payload: payload,
	})
	require.NoError(t, err)
	h.World(at("fivemile25", false))
	_, err = h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)

	result, err := h.World(at("shortfinal25", false)).Pilot(context.Background(), "going around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, fly the published missed approach, contact Approach one two eight point one seven five.",
		result.Transmission.Text)
}

// Ground owns no pavement, so this exchange is the only way an aircraft gets
// across a runway. Tower answers Ground, and Ground does the talking.
// An aircraft Ground lends this position is put across by this position, in
// its own words, on its own frequency.
//
// The whole round trip this replaces — Ground asks, Tower answers Ground,
// Ground says "cross" — is gone, and with it the failure it made possible: a
// clearance that was decided by one controller and spoken by another could be
// built and then silently dropped, which is exactly what stranded a live
// aircraft at CYYZ 15L.
func TestAnAircraftLentToCrossIsClearedAcrossByTower(t *testing.T) {
	h, runways := ottawa(t, judging("contact", 0.95, nil))

	handed, err := h.Coordination(context.Background(), lentToCross("14", "07"))
	require.NoError(t, err)
	assert.Nil(t, handed.Transmission, "nothing is said until the pilot is here")
	accepted := coordinated(t, handed.Coordination, "tower.handoff_accepted")
	assert.Equal(t, contract.RoleGround, accepted.To)

	said := checksIn(t, h)
	require.NotNil(t, said.Transmission, "an aircraft lent here to cross does not have to ask twice")
	assert.Equal(t, contract.CategoryClearance, said.Transmission.Category)
	assert.Contains(t, said.Transmission.Text, "cross runway one four")
	assert.True(t, said.Transmission.RequiresReadback)

	standing, held := runways.held("CYOW", "14/32")
	require.True(t, held, "the pavement is taken before the words are spoken")
	assert.Equal(t, "crossing", standing.Purpose)
}

// The runway is not free, so the aircraft is held — by this position, to the
// pilot, with the reason. Nothing is coordinated back to anybody.
func TestACrossingIsHeldWhenTheRunwayIsSpokenFor(t *testing.T) {
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	runways.givenTo("departing", "14/32", "departure")
	_, err := h.Coordination(context.Background(), lentToCross("14", "07"))
	require.NoError(t, err)

	said := checksIn(t, h)
	require.NotNil(t, said.Transmission)
	assert.Equal(t, contract.CategoryInstruction, said.Transmission.Category)
	assert.Contains(t, said.Transmission.Text, "hold short of runway one four")
	assert.NotContains(t, said.Transmission.Text, "cross runway")
	standing, held := runways.held("CYOW", "14/32")
	require.True(t, held)
	assert.Equal(t, "departing", standing.FlightID, "somebody else still has it")
}

// heldShortOfABusyRunway is an aircraft lent to Tower to cross a runway with
// something on it, and told to hold short.
func heldShortOfABusyRunway(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("07", "14"))
	require.NoError(t, err)
	h.World(withTraffic(at("holdshort07", true), "onrunway", "GABCD"))

	said := checksIn(t, h)
	require.NotNil(t, said.Transmission)
	require.Contains(t, said.Transmission.Text, "hold short of runway")
	require.NotContains(t, said.Transmission.Text, "cross runway")
	return h, runways
}

func TestACrossingIsHeldWhenSomethingIsOnTheRunway(t *testing.T) {
	_, runways := heldShortOfABusyRunway(t)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "an occupied runway is not taken")
}

// "Hold short, traffic on the runway" is a promise. Into Toronto ROU1962 was
// told it three times and then waited at the 24R line, as told, for three
// hours: nothing was watching for the runway to come free. It is given the
// crossing when it does, without asking again, and nothing is said while the
// runway is still busy.
func TestAHeldCrossingIsGivenWhenTheRunwayIsFree(t *testing.T) {
	h, runways := heldShortOfABusyRunway(t)

	still, err := h.World(withTraffic(at("holdshort07", true), "onrunway", "GABCD")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "nothing is said while the runway is busy")

	cleared, err := h.World(at("holdshort07", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission, "the crossing it was promised")
	assert.Contains(t, cleared.Transmission.Text, "cross runway")
	assert.True(t, cleared.Transmission.RequiresReadback)
	standing, taken := runways.held("CYOW", "07/25")
	require.True(t, taken, "the pavement is taken before the words are spoken")
	assert.Equal(t, "crossing", standing.Purpose)
}

// A handoff that names no runway cannot be taken: this position would be
// agreeing to work an aircraft for pavement nobody named.
func TestAHandoffThatNamesNoRunwayIsNotAccepted(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.95, nil))

	nameless := lentToCross("14", "07")
	nameless.Payload = []byte(`{"callsign":"TEST123","purpose":"crossing"}`)
	result, err := h.Coordination(context.Background(), nameless)
	require.NoError(t, err)
	assert.Empty(t, result.Coordination)
	assert.Equal(t, "tower_coordination_recorded", result.NoActionReason)
}

// The release, and the rule that makes it reachable.
//
// An aircraft correctly holding short is inside the margin that used to mean
// "on the runway", so a crossing that had not started looked exactly like one
// in progress and the pavement was never given back. Getting on now has to
// happen before getting off means anything.
func TestAnAircraftMustBeSeenOnTheRunwayBeforeItCanBeSeenClearOfIt(t *testing.T) {
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("07", "14"))
	require.NoError(t, err)
	checksIn(t, h)

	waiting, err := h.World(at("holdshort07", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_not_started", waiting.NoActionReason,
		"at the line, which is where Ground put them")
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held, "and the pavement stays theirs while they wait")

	onIt, err := h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_under_way", onIt.NoActionReason)

	vacated, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, stillHeld := runways.held("CYOW", "07/25")
	assert.False(t, stillHeld, "across, so the pavement comes back")
	require.NotNil(t, vacated.Transmission, "and so does the aircraft")
	assert.Contains(t, vacated.Transmission.Text, "contact Ground")
	handedBack := coordinated(t, vacated.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleGround, handedBack.To)
}

func TestDuplicateInputDoesNotRepeatTowerEffects(t *testing.T) {
	calls := 0
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"departure_request","confidence":0.95,"slots":{"runway":"25"}}`,
		}, nil
	})
	h, _ := ottawa(t, language)

	input := contract.Input{
		EventID: "same-turn", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: towerChannel},
		Station:    contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		Transcript: &contract.Transcript{Text: "ready for departure two five", Confidence: 1, TurnID: "same-turn"},
	}
	first, second, err := h.Twice(context.Background(), input)
	require.NoError(t, err)

	scenario.AssertRepeated(t, first, second)
	assert.Equal(t, 1, calls, "a replayed turn must not rerun policy")
}

func TestTowerStateSurvivesAnEmptyTurnRoundTrip(t *testing.T) {
	module := tower.New(tower.Dependencies{})
	next, err := module.Reduce(module.InitialState(), nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(module.InitialState()), string(next))

	_, err = module.Reduce(module.InitialState(), []contract.DomainEvent{{
		Kind: "ground.taxi_instruction_issued", Payload: []byte(`{}`),
	}})
	assert.Error(t, err, "Tower must refuse to reduce another controller's event")
}

// The runway is given back the moment the aeroplane is off it, which is usually
// before the pilot gets round to saying so — and if they were off this
// frequency while it happened, the release is silent and takes the handoff with
// it.
//
// A live flight landed at Toronto, rolled out while tuned to a frequency that
// is not this field's, and then came back and reported clear of the runway. The
// pavement had already been released in silence, so the report found nothing
// held, and the answer was "roger": the one word that tells a pilot nothing and
// leaves them nowhere. They went and found Ground themselves.
func TestAPilotReportingClearIsSentToGroundEvenWhenTheRunwayIsAlreadyBack(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{
		Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"position": "bravo"},
	})

	// Surveillance sees the rollout while the pilot is off this frequency, so
	// the runway goes back without a word being said.
	h.Tune(departureChannel)
	silent, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, silent.Transmission, "nothing is said to somebody who is not listening")
	_, held := runways.held("CYOW", "07/25")
	require.False(t, held, "but the pavement is free")

	// Back on frequency, the pilot says they are clear. They still need Ground.
	h.Tune(towerChannel)
	result, err := h.Pilot(context.Background(), "clear of the runway at bravo")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
}

// A field publishing several positions for a role, with nothing to say which of
// them works the aircraft, gets the first.
//
// Toronto has three Ground positions and two Tower positions. Every one of
// their frequencies reaches the role, so there is no wrong one to name; a pilot
// told "contact Ground" with no number has to find one on a chart.
func TestSeveralGroundPositionsGetTheFirstPublished(t *testing.T) {
	crowded := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_GND_S", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: 121900000},
			{ID: "CYOW_GND_N", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: 121650000},
			{ID: "CYOW_GND_C", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: 119100000},
		}, nil
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "inbound_report", Confidence: 0.95,
			Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"}},
		{Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"position": "bravo"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: crowded,
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	h.World(at("fivemile25", false))
	_, err := h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)

	result, err := h.World(at("onrunway", true)).Pilot(context.Background(), "clear of the runway")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text,
		"the first published Ground")
}

// An aircraft this position never put on a runway is not sent anywhere on its
// own say-so.
func TestAStrangerReportingClearIsJustAcknowledged(t *testing.T) {
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("runway_vacated", 0.94, map[string]string{}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	result, err := h.World(at("taxiwayclear", true)).Pilot(context.Background(), "clear of the runway")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
}

// A pilot told to contact Departure says the frequency back and goes. That is
// a readback of the handoff, not a new call, and answering it keeps the
// aircraft on a frequency it has been told to leave.
func TestAHandoffReadBackIsNotANewCall(t *testing.T) {
	h, _, _ := clearedForTakeoff(t)
	_, err := h.World(at("threshold25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "one two eight point one seven five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_handoff_read_back", result.NoActionReason)
}

// Handed on, a goodbye the frequency matcher cannot read is not answered: "1 to
// 1.9 good day" was told "stand by".
func TestAGarbledGoodbyeAfterTheHandoffIsNotAnswered(t *testing.T) {
	h, _, _ := clearedForTakeoff(t, judgementStub{Intent: "off_procedure", Confidence: 0.9})
	_, err := h.World(at("threshold25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotEmpty(t, towerState(t, h).HandedTo)

	result, err := h.Pilot(context.Background(), "1 to 8.1 7 5 good day")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_handed_on", result.NoActionReason)
}

// Sent around, and landed anyway: once clear of the runway the aircraft goes
// to Ground rather than being left on this frequency. Into Chengdu it vacated
// 20L and was answered "roger", then "stand by" when it asked for Ground (T37).
func TestAnArrivalThatLandedAfterTheGoAroundGoesToGroundOnceClear(t *testing.T) {
	h, _, _ := clearedToLand(t)

	sent, err := h.World(withTraffic(at("shortfinal25", false), "onrunway", "GABCD")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)

	vacated := rollsOutAndVacates(t, h)
	assert.Equal(t, contract.RoleGround, coordinated(t, vacated.Coordination, "tower.handoff").To)
}

func TestAnArrivalThatLandedAfterTheGoAroundAndReportsClearGoesToGround(t *testing.T) {
	h, _, _ := clearedToLand(t, judgementStub{
		Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"position": "bravo"},
	})
	_, err := h.World(withTraffic(at("shortfinal25", false), "onrunway", "GABCD")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	result, err := h.World(at("onrunway", true)).Pilot(context.Background(), "runway vacated")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
}

// At a field that publishes no Ground the tower works ground control on its
// own channel, and a landed aircraft is kept there: "remain this frequency"
// (FAA JO 7110.65 2-1-17), not "contact Ground." with nothing to tune. Into
// Hanoi that is what the pilot heard (T38).
func TestALandedAircraftRemainsOnACombinedTowerAndGround(t *testing.T) {
	saved := positions["CYOW"]
	defer func() { positions["CYOW"] = saved }()
	positions["CYOW"] = []contract.StationView{
		{ID: "CYOW_TWR_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel, CombinedWith: contract.RoleTower},
		{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 128175000},
	}
	h, _, _ := clearedToLand(t)

	result, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, remain this frequency.", result.Transmission.Text)
	assert.Equal(t, contract.RoleGround, coordinated(t, result.Coordination, "tower.handoff").To,
		"Ground is still told the aircraft is its own")
}

// Into Burbank SWA2304 touched down before runway 08 began, more than 150
// metres from the pavement, and was sent to Ground at 130 knots before it had
// reached the runway it then rolled down. On the ground short of the runway
// is landing, not clear of it: Ground gets the aircraft only once it has been
// on the runway and is off it again.
func TestAnArrivalOnTheGroundShortOfTheRunwayIsNotClearOfIt(t *testing.T) {
	h, runways, _ := clearedToLand(t)

	short := at("shortfinal25", true)
	short.Ownship.GroundspeedKts = 130
	result, err := h.World(short).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "not handed to Ground before it reaches the runway")
	assert.Equal(t, "tower_arrival_not_yet_on_the_runway", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)

	result, err = h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)

	result, err = h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ground")
}
