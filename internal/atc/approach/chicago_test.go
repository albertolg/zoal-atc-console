package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The arrival into Chicago on 27 October, at Ottawa's 08R: the runway in use,
// with 26L its reciprocal.

var ils26L = contract.Procedure{
	Kind: contract.ProcedureApproach, Ident: "I26L", Approach: contract.ApproachILS,
	Runways: []string{"26L"},
	Segments: []contract.ProcedureSegment{{
		Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "ROSIE", Path: "IF", AltitudeFt: 3000, AltitudeRule: "@"},
			{Fix: "RW26L", Path: "CF", CourseDeg: 263, AltitudeFt: 65, AltitudeRule: "@"},
		},
	}},
}

func requesting(runway string) *speaking {
	return &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": runway}},
	}}
}

// The other way from every arrival on the field is not given while anybody is
// on it: "unable", the runway in use and the approach to expect (A21).
func TestARunwayAgainstTheFlowIsRefusedWhileTheFieldIsWorking(t *testing.T) {
	h := vectoringWith(t, requesting("26L"), withLeader(relativeTo(-10, 4, 250, 8000), 6),
		nil, nil, ils08R, ils26L)

	result, err := h.Pilot(context.Background(), "request ILS runway two six left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t,
		"TEST123, unable runway two six left, traffic, runway in use zero eight right, expect ILS runway zero eight right approach.",
		result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Vectoring)
}

// With nobody else on the field it is given, and the pilot hears the runway in
// use and the wind, which on the reciprocal is a tailwind (3-5-1b, 3-5-3).
func TestARunwayAgainstTheFlowIsGivenWithNobodyElseThere(t *testing.T) {
	h := vectoringWith(t, requesting("26L"), relativeTo(-10, 4, 250, 8000), nil, nil, ils08R, ils26L)

	result, err := h.Pilot(context.Background(), "request ILS runway two six left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	text := result.Transmission.Text
	assert.Contains(t, text, "TEST123, runway in use zero eight right, wind two five zero at eight, ")
	assert.Contains(t, text, "vectors ILS runway two six left approach")
	require.NotNil(t, approachState(t, h).Vectoring)
	assert.Equal(t, "26L", approachState(t, h).Vectoring.Runway)
	assert.NotContains(t, approachState(t, h).Assigned.Text, "runway in use",
		"what is read back is the instruction, not the advisory before it")
}

// Into Chicago the extension for being too high was given, and given again two
// seconds later because the aircraft had not turned yet, and then the
// extensions were spent and the aircraft was cleared at 13,000 feet (A22).
func TestAnExtensionIsGivenOnceAndTheAircraftLeftToFlyIt(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	high := relativeTo(15, 3, trueCourse08R+90, 7500)
	extended, err := h.Advance(flown).World(high).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, extended.Transmission)
	require.Equal(t, uint8(1), approachState(t, h).Vectoring.Extensions)

	for tick := range 2 {
		quiet, err := h.Advance(2*time.Second).World(high).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, quiet.Transmission, "tick %d: the pilot has not heard it yet", tick)
	}
	assert.Equal(t, uint8(1), approachState(t, h).Vectoring.Extensions)
	assert.Nil(t, approachState(t, h).Approach, "nobody is cleared from 7,500 feet at thirteen miles")
}

// A deadline set for an instruction since replaced reminds the pilot of
// nothing: four reminders of one clearance in ten seconds was the replaced
// instructions' timers (A24).
func TestAReplacedInstructionsDeadlineIsNotAReminder(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	_, err := h.Pilot(context.Background(), "field in sight")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Approach)

	result, err := h.Advance(readbackWindow).TimerID(context.Background(), "an-earlier-descent:readback", "approach.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "approach_reminder_superseded", result.NoActionReason)
}

// A safety alert's resolution stands for a minute. Into Chicago the encounter
// was called over four seconds after it was said and the descent it had
// stopped was given straight back (A25).
func TestAnAlertIsNotOverTheMomentItIsSaid(t *testing.T) {
	h := arriving(t)
	first, err := h.World(converging(out(15, 45, 8000))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "traffic alert")

	_, err = h.Advance(4*time.Second).World(out(14, 45, 8000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.NotEmpty(t, approachState(t, h).AlertedTracks)
}

// Handed over high and fast with nobody ahead, the arrival is given no speed:
// speed is for spacing (FAA JO 7110.65 5-7-1), and the 250-knot limit below
// 10,000 feet is the pilot's own (14 CFR 91.117). A26 slowed it, which is not
// what a controller does (A45).
func TestAHighFastArrivalWithNobodyAheadIsGivenNoSpeed(t *testing.T) {
	h := vectoringWith(t, requestingTheILS(), flying(relativeTo(-25, 6, 250, 22000), "A319", 320),
		nil, characteristics(), ils08R)

	vectors, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, vectors.Transmission)
	assert.NotContains(t, vectors.Transmission.Text, "speed")

	lower, err := h.Advance(flown).World(flying(relativeTo(20, 4, trueCourse08R+180, 9500), "A319", 280)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if lower.Transmission != nil {
		assert.NotContains(t, lower.Transmission.Text, "speed")
	}
	assert.Zero(t, approachState(t, h).SpeedKts)
}

// Cut off by the transcriber while an instruction is waiting to be read back,
// it is the readback in doubt, not a question to stand by for (A27).
func TestAGarbledReadbackIsNotStoodBy(t *testing.T) {
	model := requestingTheILS()
	model.turns = append(model.turns, judgementStub{Intent: "unknown", Confidence: 0.9})
	model.readback = readbackVerdict{Verdict: "unverified", Confidence: 0.3}
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "send and maintain force out of the")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "stand by")
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
}
