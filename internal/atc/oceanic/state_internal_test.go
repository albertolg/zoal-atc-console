package oceanic

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reduce is one event applied to a state, and the failure a test wants to see
// rather than a stack trace.
func reduce(t *testing.T, state State, kind string, payload any) State {
	t.Helper()
	event, err := contract.Event(kind, payload)
	require.NoError(t, err)
	body, err := json.Marshal(state)
	require.NoError(t, err)
	next, err := (&Module{}).Reduce(body, []contract.DomainEvent{event})
	require.NoError(t, err)
	var reduced State
	require.NoError(t, json.Unmarshal(next, &reduced))
	return reduced
}

// A record this position cannot read is not reduced into a state that looks
// worked: whatever it said, the level, the handoff and the emergency in it are
// gone, and inventing them is worse than refusing.
func TestAnEventThisPositionCannotReadIsRefused(t *testing.T) {
	for _, kind := range []string{
		eventClearanceWorked, eventFlightSessionEnded, eventPilotTurnObserved,
		eventPositionReported, eventAltitudeQueried, eventLevelIssued, eventLevelRefused,
		eventTransmissionConfirmed, eventLevelWithdrawn, eventReadbackRejected,
		eventReadbackOverdue, eventHandedOff, eventHandoffOffered, eventHandoffAnswered,
		eventCoordinationSeen, eventDeliveryRecorded, eventEmergencyDeclared,
	} {
		t.Run(kind, func(t *testing.T) {
			event := contract.DomainEvent{Kind: kind, Payload: json.RawMessage(`"not a payload"`)}
			_, err := (&Module{}).Reduce(encodeState(initialState()), []contract.DomainEvent{event})
			assert.Error(t, err, "%s is refused rather than reduced to nothing", kind)
		})
	}
}

func TestAStateThisPositionDidNotWriteIsRefused(t *testing.T) {
	_, err := decodeState(json.RawMessage(`not json`))
	assert.Error(t, err)

	_, err = decodeState(json.RawMessage(`{"schemaVersion":1}`))
	assert.Error(t, err, "a record written under another schema is not this one's")
}

// A level issued is the level this position is now waiting to hear read back,
// and the only one it will confirm or withdraw.
func TestALevelIssuedIsTheOneOutstanding(t *testing.T) {
	issued := Level{ID: "tx-1", AltitudeFt: 37000, Text: "climb and maintain flight level three seven zero"}
	state := reduce(t, initialState(), eventLevelIssued, levelIssued{Level: issued})
	require.NotNil(t, state.Assigned)
	assert.Equal(t, "tx-1", state.Assigned.ID)
	assert.Equal(t, 37000, state.Assigned.AltitudeFt)
	assert.False(t, state.Assigned.Heard)

	// A confirmation, a reminder and a withdrawal about some other transmission
	// leave this one alone: they are not about it.
	other := "tx-0"
	state = reduce(t, state, eventTransmissionConfirmed, transmissionConfirmed{ID: other})
	require.NotNil(t, state.Assigned)
	assert.False(t, state.Assigned.Heard)

	state = reduce(t, state, eventReadbackOverdue, readbackOverdue{ID: other})
	assert.Zero(t, state.Assigned.Reminders)

	state = reduce(t, state, eventLevelWithdrawn, levelWithdrawn{ID: other})
	require.NotNil(t, state.Assigned, "another transmission's withdrawal is not this one's")
}

func TestAConfirmedLevelIsHeardAndAWithdrawnOneGone(t *testing.T) {
	issued := Level{ID: "tx-1", AltitudeFt: 37000}
	state := reduce(t, initialState(), eventLevelIssued, levelIssued{Level: issued})

	confirmed := reduce(t, state, eventTransmissionConfirmed, transmissionConfirmed{ID: "tx-1", ReadBack: true})
	require.NotNil(t, confirmed.Assigned)
	assert.True(t, confirmed.Assigned.Heard)
	assert.True(t, confirmed.Assigned.ReadBack)

	reminded := reduce(t, confirmed, eventReadbackOverdue, readbackOverdue{ID: "tx-1"})
	assert.Equal(t, uint8(1), reminded.Assigned.Reminders)

	withdrawn := reduce(t, reminded, eventLevelWithdrawn, levelWithdrawn{ID: "tx-1"})
	assert.Nil(t, withdrawn.Assigned)
}

// A refusal is recorded and changes nothing: the level was never given.
func TestARefusedLevelChangesNothing(t *testing.T) {
	state := reduce(t, initialState(), eventLevelRefused, levelRefused{AltitudeFt: 29000, Reason: "outside_this_area"})
	assert.Nil(t, state.Assigned)
}

// What became of a transmission matters more here than anywhere else: with no
// radar, a level the pilot never heard is a level nobody would notice them not
// flying.
func TestWhatBecameOfATransmissionIsRemembered(t *testing.T) {
	failed := reduce(t, initialState(), eventDeliveryRecorded,
		deliveryRecorded{TransmissionID: "tx-1", Delivered: false, Reason: "aircraft_not_addressable"})
	assert.Equal(t, "aircraft_not_addressable", failed.LastDeliveryFailure)

	delivered := reduce(t, failed, eventDeliveryRecorded, deliveryRecorded{TransmissionID: "tx-1", Delivered: true})
	assert.Empty(t, delivered.LastDeliveryFailure, "a transmission that arrived clears the last failure")
}

// The handoff is the record of where the aircraft went, and it ends every
// offer this position had outstanding.
func TestAHandedOnAircraftIsRememberedAndItsOffersCleared(t *testing.T) {
	state := initialState()
	state.Offers.Offered(contract.PendingOffer{ID: "offer-1", Station: "EGGX_OCEANIC", At: time.Now()})

	handed := reduce(t, state, eventHandedOff, handedOff{
		To: contract.RoleOceanic, Station: "EGGX_OCEANIC", FrequencyHz: 8_879_000,
	})
	assert.Equal(t, string(contract.RoleOceanic), handed.HandedTo)
	assert.Equal(t, contract.FrequencyHz(8_879_000), handed.HandedFrequencyHz)
	assert.Nil(t, handed.Offers.Pending)
}

// A position report is the whole of what this position knows between one report
// and the next, and a new one clears the question asked about the last.
func TestAReportReplacesTheLastAndClearsTheQuestion(t *testing.T) {
	queried := reduce(t, initialState(), eventAltitudeQueried, altitudeQueried{ReportedFt: 35000, ObservedFt: 33000})
	assert.True(t, queried.AltitudeQueried)

	reported := reduce(t, queried, eventPositionReported, positionReported{AltitudeFt: 34000, NextFix: "DOGAL"})
	assert.Equal(t, uint64(1), reported.Reports)
	assert.Equal(t, 34000, reported.ReportedAltitudeFt)
	assert.Equal(t, "DOGAL", reported.NextFix)
	assert.False(t, reported.AltitudeQueried)

	// A report with neither in it keeps what was last said rather than
	// forgetting it, because a pilot who says only "position" has not
	// withdrawn a level.
	again := reduce(t, reported, eventPositionReported, positionReported{})
	assert.Equal(t, uint64(2), again.Reports)
	assert.Equal(t, 34000, again.ReportedAltitudeFt)
	assert.Equal(t, "DOGAL", again.NextFix)
}

// A different clearance is a different journey, and everything remembered was
// about the last one.
func TestANewJourneyForgetsWhatWasRemembered(t *testing.T) {
	worked := reduce(t, initialState(), eventClearanceWorked, clearanceWorked{Clearance: "cx-1"})
	worked.Reports, worked.NextFix = 3, "DOGAL"

	for _, one := range []struct {
		name    string
		payload clearanceWorked
	}{
		{"a different clearance", clearanceWorked{Clearance: "cx-2", Previous: "cx-1"}},
		{"reset", clearanceWorked{Clearance: "cx-1", Previous: "cx-1", Reset: true}},
	} {
		t.Run(one.name, func(t *testing.T) {
			forgotten := reduce(t, worked, eventClearanceWorked, one.payload)
			assert.Equal(t, one.payload.Clearance, forgotten.Clearance)
			assert.Zero(t, forgotten.Reports, "the last journey's report is not this one's")
			assert.Empty(t, forgotten.NextFix)
		})
	}

	// The same clearance again is the same journey, and nothing goes.
	same := reduce(t, worked, eventClearanceWorked, clearanceWorked{Clearance: "cx-1"})
	assert.Equal(t, uint64(3), same.Reports)
}

func TestANewFlightForgetsEverything(t *testing.T) {
	worked := reduce(t, initialState(), eventPilotTurnObserved, pilotTurnObserved{Intent: "position_report"})
	worked.Reports, worked.NextFix, worked.HandedTo = 2, "DOGAL", "oceanic"

	ended := reduce(t, worked, eventFlightSessionEnded, flightSessionEnded{})
	assert.Equal(t, initialState(), ended, "all of it goes rather than chosen fields")
}

func TestACoordinationAndAnEmergencyAreRecorded(t *testing.T) {
	seen := reduce(t, initialState(), eventCoordinationSeen, coordinationSeen{Kind: "center.handoff"})
	assert.Equal(t, "center.handoff", seen.LastCoordination)

	declared := reduce(t, seen, eventEmergencyDeclared,
		emergencyDeclared{Emergency: Emergency{Distress: true, Problem: "engine failure"}})
	require.NotNil(t, declared.Emergency)
	assert.True(t, declared.Emergency.Distress)
	assert.Equal(t, "engine failure", declared.Emergency.Problem)
	assert.Equal(t, "distress", declared.Emergency.Label())
}

// The words an instruction is kept in are said again later in whichever
// language the pilot chose, and in English when they did not.
func TestAKeptLevelIsSaidInWhicheverLanguageIsAsked(t *testing.T) {
	english := Level{ID: "tx-1", Text: "climb and maintain flight level three seven zero",
		Said: map[contract.Language]string{contract.LanguageSpanish: "subir y mantener nivel de vuelo tres siete cero"}}
	assert.Equal(t, "climb and maintain flight level three seven zero", english.words().In(contract.LanguageEnglish))
	assert.Equal(t, "subir y mantener nivel de vuelo tres siete cero", english.words().In(contract.LanguageSpanish))

	without := Level{ID: "tx-2", Text: "climb and maintain flight level three seven zero"}
	assert.Equal(t, "climb and maintain flight level three seven zero", without.words().In(contract.LanguageSpanish),
		"a language with no translation of it hears English rather than nothing")
}
