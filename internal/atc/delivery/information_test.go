package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// broadcastingInfo is a field putting out an information letter.
func broadcastingInfo(letter string) contract.ATIS {
	return contract.ATISFunc(func(_ context.Context, airportID string) (contract.Broadcast, bool, error) {
		return contract.Broadcast{
			Facility: airportID, FrequencyHz: 121150000,
			Letter: letter, RunwayInUse: "25",
		}, true, nil
	})
}

func withATIS(t *testing.T, model contract.LanguageModel, information contract.ATIS) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Information: information,
	})
}

func askingWith(slots map[string]string) contract.LanguageModel {
	return judging("clearance_request", 0.95, slots)
}

// A pilot who has not said they have the current information is asked to have
// it, under the letter the field is broadcasting.
func TestAPilotWithoutTheCurrentInformationIsAsked(t *testing.T) {
	h := withATIS(t, askingWith(map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "8000",
	}), broadcastingInfo("B"))

	text, clearance := issuedClearance(t, h, "IFR to CYYZ, eight thousand")
	assert.Contains(t, text, "advise you have information Bravo")
	assert.Equal(t, "B", clearance.Information)
	assert.True(t, clearance.AdviseInformation)
	require.NoError(t, h.Played(t.Context()))
	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, menu.Items)
	readback := menu.Items[0]
	require.True(t, readback.Readback)
	assert.NotContains(t, readback.Sentence, "information Bravo")
	assert.Contains(t, readback.Sentence, "squawk")
	assert.Contains(t, readback.Sentence, "eight thousand")
}

// A pilot who reported the current letter is not asked for it again.
func TestAPilotWhoHasTheCurrentInformationIsNotAsked(t *testing.T) {
	h := withATIS(t, askingWith(map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "8000", "information": "B",
	}), broadcastingInfo("B"))

	text, clearance := issuedClearance(t, h, "IFR to CYYZ, eight thousand, with information bravo")
	assert.NotContains(t, text, "advise you have information")
	assert.False(t, clearance.AdviseInformation)
}

// A pilot who reported a letter that is no longer current is asked for the one
// that is.
func TestAStaleInformationLetterIsCorrected(t *testing.T) {
	h := withATIS(t, askingWith(map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "8000", "information": "A",
	}), broadcastingInfo("C"))

	text, _ := issuedClearance(t, h, "IFR to CYYZ, eight thousand, information alpha")
	assert.Contains(t, text, "advise you have information Charlie")
}

// The one a controller must never get wrong. A field this console cannot see an
// ATIS for is not a field with no ATIS, and neither is one whose source failed.
// Both say nothing at all rather than making a statement about the facility.
func TestNothingIsSaidAboutAnATISThisConsoleCannotSee(t *testing.T) {
	for name, information := range map[string]contract.ATIS{
		"no source configured": nil,
		"the field publishes none": contract.ATISFunc(func(context.Context, string) (contract.Broadcast, bool, error) {
			return contract.Broadcast{}, false, nil
		}),
		"the source failed": contract.ATISFunc(func(context.Context, string) (contract.Broadcast, bool, error) {
			return contract.Broadcast{}, false, assert.AnError
		}),
		"broadcasting, but nothing current behind it": contract.ATISFunc(func(_ context.Context, airportID string) (contract.Broadcast, bool, error) {
			return contract.Broadcast{Facility: airportID, FrequencyHz: 121150000}, true, nil
		}),
	} {
		t.Run(name, func(t *testing.T) {
			h := withATIS(t, askingWith(map[string]string{
				"destination_icao": "CYYZ", "altitude_ft": "8000",
			}), information)

			text, clearance := issuedClearance(t, h, "IFR to CYYZ, eight thousand")
			assert.NotContains(t, text, "information")
			assert.False(t, clearance.AdviseInformation)
			require.Empty(t, clearance.Information)
		})
	}
}
