package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func identityRefused(t *testing.T, result atcruntime.Result) (string, string, bool) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "ground.identity_unsettled" {
			continue
		}
		var payload struct {
			Claimed string `json:"claimed"`
			Known   string `json:"known"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Claimed, payload.Known, true
	}
	return "", "", false
}

func taxiingAs(t *testing.T, known, claimed string) *scenario.Harness {
	t.Helper()
	slots := map[string]string{"destination": "runway 07"}
	if claimed != "" {
		slots["callsign"] = claimed
	}
	h := complexGround(t, judging("taxi_request", 0.96, slots))
	h.Flight(contract.FlightView{
		ID: "flight-1", Callsign: known, ActiveFrequencyHz: groundChannel,
	})
	h.World(at("gate12"))
	return h
}

func TestGroundDoesNotIssueTaxiWhileTheVoiceAndFlightDisagree(t *testing.T) {
	h := taxiingAs(t, "N050SB", "AC21")

	result, err := h.Pilot(context.Background(), "AC21, ready to taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "verify callsign")
	assert.NotContains(t, result.Transmission.Text, "AC21",
		"asking is not adopting a callsign the console does not hold")
	assert.Nil(t, groundState(t, h).Taxi)

	claimed, known, found := identityRefused(t, result)
	require.True(t, found)
	assert.Equal(t, "AC21", claimed)
	assert.Equal(t, "N050SB", known)
}

func TestGroundTreatsSimilarCallsignsAsDifferentAircraft(t *testing.T) {
	h := taxiingAs(t, "AC21", "AC212")

	result, err := h.Pilot(context.Background(), "AC212, taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestGroundDoesNotRepairAmbiguousNumberWordsInACallsign(t *testing.T) {
	h := taxiingAs(t, "N123", "november one twenty three")

	result, err := h.Pilot(context.Background(), "November one twenty three, taxi zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestGroundAcceptsFormattingDigitsAndPhoneticsForTheSameCallsign(t *testing.T) {
	for _, claimed := range []string{"N123", "N 1 2 3", "november one two three"} {
		h := taxiingAs(t, "N123", claimed)
		result, err := h.Pilot(context.Background(), "November one two three, taxi runway zero seven")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category, claimed)
		assert.NotNil(t, groundState(t, h).Taxi, claimed)
	}
}

func TestGroundDoesNotTreatAnOmittedCallsignAsAMismatch(t *testing.T) {
	h := taxiingAs(t, "N123", "")

	result, err := h.Pilot(context.Background(), "ready to taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
}

// Into Toronto "Air Canada two-one" came through as "Air Canada 2 run", the
// model kept "Air Canada 2" as the callsign, and Ground answered the only Air
// Canada on the frequency with "verify callsign" (G59). "Run" right after a
// digit of the callsign is the transcriber's "one".
func TestAOneHeardAsRunAfterADigitIsStillTheCallsign(t *testing.T) {
	h := taxiingAs(t, "AC21", "AC 2")

	result, err := h.Pilot(context.Background(), "Ground, AC 2 run, request taxi to runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "verify callsign")
	_, _, refused := identityRefused(t, result)
	assert.False(t, refused)
}

// Not a licence to drop digits: a claim that is not the start of the callsign,
// or a run that is not after one of its digits, is still somebody else.
func TestRunIsNotAOneAnywhereElse(t *testing.T) {
	h := taxiingAs(t, "AC21", "AC 3")
	result, err := h.Pilot(context.Background(), "Ground, AC 3 run, request taxi to runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify callsign")
}
