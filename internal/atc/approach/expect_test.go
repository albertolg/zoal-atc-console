package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// expecting is the 08R ILS field with the runway in use known, and an arrival
// checking in without naming a runway, as one off a STAR does.
func expecting(t *testing.T, model contract.LanguageModel, world contract.WorldView) (*scenario.Harness, string) {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	h := working(t, at08R(model, field, threshold08R))
	h.World(world)
	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// Into Toronto off IMEBA9, the only thing said after radar contact was "report
// Toronto Lester B Pearson Intl in sight", at forty-six miles and fifteen
// thousand feet: no runway and no approach to brief. The check-in names both
// (FAA JO 7110.65 4-7-10), and the ILS where the runway has one.
func TestACheckInIsToldTheRunwayAndTheApproachToExpect(t *testing.T) {
	h, said := expecting(t, judging("check_in", 0.95, nil),
		relativeTo(40, 6, 99, 15000))

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "Expect ILS runway zero eight right approach.")
	assert.NotContains(t, said, "in sight")
	assert.Equal(t, "08R", approachState(t, h).Runway)
	assert.Nil(t, approachState(t, h).Approach, "told what to expect, not yet cleared")
}

// Closer in, the arrival is run onto that approach without having to ask for
// it: vectors toward final with the descent to the altitude it is joined at.
func TestAnArrivalIsVectoredForTheApproachItWasToldToExpect(t *testing.T) {
	h, _ := expecting(t, judging("check_in", 0.95, nil),
		relativeTo(40, 6, 99, 15000))

	// Still forty miles out: nothing yet.
	far, err := h.World(relativeTo(40, 6, 99, 12000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if far.Transmission != nil {
		assert.NotContains(t, far.Transmission.Text, "vectors")
	}

	// Twenty miles out, abeam on a downwind: turned toward final.
	near, err := h.Advance(flown).World(relativeTo(-2, 6, 279, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, near.Transmission)
	assert.Contains(t, near.Transmission.Text, "ILS runway zero eight right approach")
	require.True(t, approachState(t, h).Vectoring != nil || approachState(t, h).Approach != nil)
}

// A pilot reporting the field in sight without naming a runway is landing on
// the one in use, not asked which.
func TestTheFieldInSightWithNoRunwayNamedIsTheRunwayInUse(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "field_in_sight", Confidence: 0.95},
	}}
	h, _ := expecting(t, model, relativeTo(40, 6, 99, 15000))

	result, err := h.Pilot(context.Background(), "field in sight, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared visual approach runway zero eight right")
}

// At CYUL, "expect ILS runway zero six left approach" said back was answered
// "say again". The expectation is information; repeating it is the pilot
// acknowledging it, and nothing is owed back (A11).
func TestRepeatingTheExpectedApproachIsAcknowledgedNotSayAgain(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R", "approach": "ils"}},
	}}
	h, said := expecting(t, model, relativeTo(40, 6, 99, 15000))
	require.Contains(t, said, "Expect ILS runway zero eight right approach.")

	result, err := h.Pilot(context.Background(), "descend and maintain three thousand, expect ILS runway zero eight right approach, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing is owed back")
}

// Reading back an instruction nobody gave is still "say again": silence would
// read as confirming a clearance this position never issued.
func TestReadingBackAClearanceNeverIssuedIsStillSayAgain(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R", "altitude_ft": "3000", "heading": "050"}},
	}}
	// Checked in at the altitude the approach is joined at, so the
	// identification carries no descent and nothing is outstanding.
	h, _ := expecting(t, model, relativeTo(40, 6, 99, 3000))

	result, err := h.Pilot(context.Background(), "heading zero five zero, maintain three thousand, cleared ILS zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say again")
}
