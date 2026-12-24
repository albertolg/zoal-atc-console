package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// atThreeSixZero is an aircraft cleared to and level at flight level three six
// zero, westbound, with the pilot's next calls judged as the scenario says.
func atThreeSixZero(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h := separating(t, newLevelBook(), append([]judgementStub{
		requesting("36000"), {Intent: "readback", Confidence: 0.95},
	}, next...)...)
	h.World(westbound(36000))
	_, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level three six zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "flight level three six zero, test one two three")
	require.NoError(t, err)
	_, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Equal(t, 36000, centerState(t, h).EstablishedFt)
	return h
}

// Replayed into Miami, Center believed AC21 was at flight level three eight
// zero while Mode C showed it in the twenties, and built a traffic alert and a
// returned level on the wrong number. A Mode C readout 300 feet or more off a
// level the aircraft had reached is a deviation, and is asked about once
// (FAA JO 7110.65 5-2-15).
func TestAnAircraftOffItsLevelIsAskedToVerify(t *testing.T) {
	h := atThreeSixZero(t)

	off, err := h.World(westbound(33000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, off.Transmission)
	assert.Equal(t, "TEST123, verify assigned altitude flight level three six zero, showing flight level three three zero.",
		off.Transmission.Text)
	assert.Equal(t, 36000, centerState(t, h).QueriedFt)

	again, err := h.World(westbound(32800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "verify assigned altitude", "asked once")
	}
}

// Within the tolerance is at the level, and an aircraft on its way to a level
// it has not reached is not off it.
func TestNoVerifyAtTheLevelOrOnTheWayToIt(t *testing.T) {
	h := atThreeSixZero(t)
	within, err := h.World(westbound(36250)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if within.Transmission != nil {
		assert.NotContains(t, within.Transmission.Text, "verify")
	}

	climbing := separating(t, newLevelBook(), requesting("36000"), judgementStub{Intent: "readback", Confidence: 0.95})
	climbing.World(westbound(30000))
	_, err = climbing.Pilot(context.Background(), "montreal center, test one two three, flight level three zero zero")
	require.NoError(t, err)
	_, err = climbing.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	onTheWay, err := climbing.World(westbound(33000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if onTheWay.Transmission != nil {
		assert.NotContains(t, onTheWay.Transmission.Text, "verify")
	}
}

// The answer is reconciled with a clearance from where the aircraft is, so
// the controller and the pilot hold the same number again.
func TestTheAnswerToAVerifyIsAClearanceFromWhereTheAircraftIs(t *testing.T) {
	h := atThreeSixZero(t, judgementStub{Intent: "readback", Confidence: 0.9,
		Slots: map[string]string{"altitude_ft": "33000"}})
	_, err := h.World(westbound(33000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	answer, err := h.Pilot(context.Background(), "level flight level three three zero, test one two three")
	require.NoError(t, err)
	require.NotNil(t, answer.Transmission)
	assert.Equal(t, "TEST123, maintain flight level three three zero.", answer.Transmission.Text)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 33000, centerState(t, h).Assigned.AltitudeFt)

	settled, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if settled.Transmission != nil {
		assert.NotContains(t, settled.Transmission.Text, "verify")
	}
}

// The pilot says the assigned level and the readout disagrees at a flight
// level: the altimeter is the first suspect (5-2-15, 29.92 at and above
// FL180).
func TestThePilotAtTheAssignedLevelGetsAnAltimeterCheck(t *testing.T) {
	h := atThreeSixZero(t, judgementStub{Intent: "readback", Confidence: 0.9,
		Slots: map[string]string{"altitude_ft": "36000"}})
	_, err := h.World(westbound(33000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	answer, err := h.Pilot(context.Background(), "maintaining flight level three six zero, test one two three")
	require.NoError(t, err)
	require.NotNil(t, answer.Transmission)
	assert.Equal(t, "TEST123, verify using two niner niner two as your altimeter setting, verify flight level.",
		answer.Transmission.Text)
}

// Out of Cleveland the altimeter was checked and the pilot said the assigned
// level again, and the answer was the same level again: "climb and maintain
// flight level three eight zero", read back, issued again, with a reminder each
// time. Once the altimeter has been checked, the pilot saying the level is the
// end of it; the level is never reissued as a correction to itself.
func TestTheLevelIsNotReissuedAfterTheAltimeterCheck(t *testing.T) {
	saying360 := judgementStub{Intent: "readback", Confidence: 0.9,
		Slots: map[string]string{"altitude_ft": "36000"}}
	h := atThreeSixZero(t, saying360, saying360)
	_, err := h.World(westbound(35600)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	check, err := h.Pilot(context.Background(), "maintaining flight level three six zero, test one two three")
	require.NoError(t, err)
	require.NotNil(t, check.Transmission)
	require.Contains(t, check.Transmission.Text, "verify using two niner niner two")

	again, err := h.Pilot(context.Background(), "flight level three six zero, test one two three")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "climb and maintain")
		assert.NotContains(t, again.Transmission.Text, "descend and maintain")
	}
}

// At a flight level the readout is the pressure altitude where the aircraft
// sends one. At FL380 on standard on a cold, high-pressure day an aircraft is
// 37,692 feet above the sea, and is at its level.
func TestAFlightLevelIsComparedWithThePressureAltitude(t *testing.T) {
	h := atThreeSixZero(t)
	view := westbound(35650)
	view.Ownship.PressureAltitudeFt, view.Ownship.PressureAltitudeKnown = 36010, true
	at, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if at.Transmission != nil {
		assert.NotContains(t, at.Transmission.Text, "verify")
	}
}

// Into Punta Cana, ACA252 was assigned flight level three seven zero while
// descending through it at 2,400 feet a minute, "seen at" it a second later,
// and asked to verify it ten seconds after that — before the instruction had
// played in the cockpit (C89). A level is reached only once it has been heard;
// one heard and then gone through is still an overshoot.
func TestALevelPassedBeforeItIsHeardIsNotADeviation(t *testing.T) {
	h := separating(t, newLevelBook(), requesting("28000"))
	h.World(westbound(30000))
	_, err := h.Pilot(context.Background(), "montreal center, test one two three, flight level three zero zero")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request flight level two eight zero")
	require.NoError(t, err)
	require.Equal(t, 28000, centerState(t, h).Assigned.AltitudeFt)

	_, err = h.World(westbound(28100)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Zero(t, centerState(t, h).EstablishedFt, "passing through, not yet heard")
	below, err := h.World(westbound(27500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if below.Transmission != nil {
		assert.NotContains(t, below.Transmission.Text, "verify")
	}

	require.NoError(t, h.Played(context.Background()))
	_, err = h.World(westbound(28000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Equal(t, 28000, centerState(t, h).EstablishedFt)
	off, err := h.World(westbound(27500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, off.Transmission)
	assert.Contains(t, off.Transmission.Text, "verify assigned altitude flight level two eight zero")
}

// DAL1561 fell thirty thousand feet after one unanswered verify and heard
// nothing else. Still going down with nothing said, it is asked once more, and
// asked what it intends (#1386).
func TestAnAircraftStillFallingAfterAnUnansweredVerifyIsAskedItsIntentions(t *testing.T) {
	h := atThreeSixZero(t)
	report := func(altitudeFt float64) string {
		result, err := h.World(westbound(altitudeFt)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission == nil {
			return ""
		}
		return result.Transmission.Text
	}
	require.Contains(t, report(35500), "verify assigned altitude")
	assert.NotContains(t, report(34000), "say intentions", "not yet three thousand feet down")
	assert.Equal(t, "TEST123, showing flight level three two zero, descending, say intentions.", report(32000))
	assert.NotContains(t, report(28000), "say intentions", "asked once")
}

// A pilot who has called since the verify is talking, and one who stopped
// descending is not falling.
func TestAnAircraftThatAnsweredOrLevelledIsNotAskedItsIntentions(t *testing.T) {
	answered := atThreeSixZero(t)
	_, err := answered.World(westbound(35500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	answered.Captured(40)
	result, err := answered.World(westbound(31000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "say intentions")
	}

	level := atThreeSixZero(t)
	_, err = level.World(westbound(32500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	result, err = level.World(westbound(32400)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "say intentions")
	}
}
