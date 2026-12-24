package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func publishedTelephony() contract.Telephony {
	return contract.TelephonyFunc(func(designator string) (string, bool) {
		spoken, found := map[string]string{"DAL": "DELTA", "ACA": "AIR CANADA", "UAL": "UNITED"}[designator]
		return spoken, found
	})
}

func flyingAsAirline(t *testing.T, callsign string, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(), Telephony: publishedTelephony(),
	})
	h.Telephony(publishedTelephony())
	h.Flight(contract.FlightView{ID: "flight-1", Callsign: callsign, ActiveFrequencyHz: deliveryChannel})
	return h
}

// DAL114 at CYYZ called Delivery as "Delta 114" and was told "verify callsign"
// on the request and on four readbacks. That is the callsign, said the way an
// airline's is said, and the clearance goes out addressed the same way.
func TestAnAirlineCallsignSaidByItsTelephonyIsTheSameCallsign(t *testing.T) {
	for _, claimed := range []string{"Delta 114", "Delta one fourteen", "delta one one four", "Delta Alpha Lima 114", "DAL114"} {
		t.Run(claimed, func(t *testing.T) {
			h := flyingAsAirline(t, "DAL114", requestingAs(claimed))

			result, err := h.Pilot(context.Background(), "Pearson delivery, "+claimed+", IFR to CYYZ")
			require.NoError(t, err)
			_, _, refused := identityRefused(t, result)
			assert.False(t, refused, "the pilot said their own callsign")
			require.NotNil(t, result.Transmission)
			assert.True(t, strings.HasPrefix(result.Transmission.Text, "Delta one fourteen, cleared to"),
				result.Transmission.Text)
		})
	}
}

// Another operator, or another flight number, is still somebody else.
func TestAnotherAirlinesTelephonyIsNotThisCallsign(t *testing.T) {
	for _, claimed := range []string{"United 114", "Delta 141", "Delta one forty"} {
		t.Run(claimed, func(t *testing.T) {
			h := flyingAsAirline(t, "DAL114", requestingAs(claimed))
			result, err := h.Pilot(context.Background(), "delivery, "+claimed+", IFR to CYYZ")
			require.NoError(t, err)
			_, _, refused := identityRefused(t, result)
			assert.True(t, refused)
		})
	}
}

// published is the table with companies, as FAA JO 7340.2 publishes them.
type published map[string][2]string

func (p published) Telephony(designator string) (string, bool) {
	row, found := p[designator]
	return row[0], found
}

func (p published) Company(designator string) (string, bool) {
	row, found := p[designator]
	return row[1], found && row[1] != ""
}

func withCompanies() published {
	return published{
		"ANZ": {"NEW ZEALAND", "AIR NEW ZEALAND LTD"},
		"BAW": {"SPEEDBIRD", "BRITISH AIRWAYS"},
		"DAL": {"DELTA", "DELTA AIR LINES, INC."},
	}
}

func flyingWithCompanies(t *testing.T, callsign string, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(), Telephony: withCompanies(),
	})
	h.Telephony(withCompanies())
	h.Flight(contract.FlightView{ID: "flight-1", Callsign: callsign, ActiveFrequencyHz: deliveryChannel})
	return h
}

// Queenstown, 10 November 2026. ANZ1551 called "Air New Zealand fifteen
// fifty-one" and was asked to verify its callsign. NEW ZEALAND is ANZ's
// telephony and AIR NEW ZEALAND is its company: a pilot naming the company
// they fly for has said who they are. The reply still uses the telephony
// (FAA JO 7110.65 2-4-20).
func TestAPilotNamingTheirCompanyHasSaidTheirCallsign(t *testing.T) {
	cases := map[string][]string{
		"ANZ1551": {"Air New Zealand 1551", "Air New Zealand fifteen fifty-one", "New Zealand 1551"},
		"BAW12":   {"British Airways 12", "Speedbird one two"},
		"DAL114":  {"Delta Air Lines 114", "Delta 114"},
	}
	for callsign, claims := range cases {
		for _, claimed := range claims {
			t.Run(claimed, func(t *testing.T) {
				h := flyingWithCompanies(t, callsign, requestingAs(claimed))
				result, err := h.Pilot(context.Background(), "delivery, "+claimed+", IFR to CYYZ")
				require.NoError(t, err)
				_, _, refused := identityRefused(t, result)
				assert.False(t, refused, "the pilot said their own callsign")
			})
		}
	}

	h := flyingWithCompanies(t, "ANZ1551", requestingAs("Air New Zealand 1551"))
	result, err := h.Pilot(context.Background(), "delivery, Air New Zealand 1551, IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.True(t, strings.HasPrefix(result.Transmission.Text, "New Zealand fifteen fifty-one, cleared to"),
		result.Transmission.Text)
}

// The company is a name, not a wildcard: a different flight number, or one
// word of it on its own, is still somebody else.
func TestOneWordOfACompanyIsNotItsName(t *testing.T) {
	for _, claimed := range []string{"Air New Zealand 1552", "Air 1551", "British 12"} {
		t.Run(claimed, func(t *testing.T) {
			callsign := "ANZ1551"
			if strings.HasPrefix(claimed, "British") {
				callsign = "BAW12"
			}
			h := flyingWithCompanies(t, callsign, requestingAs(claimed))
			result, err := h.Pilot(context.Background(), "delivery, "+claimed+", IFR to CYYZ")
			require.NoError(t, err)
			_, _, refused := identityRefused(t, result)
			assert.True(t, refused)
		})
	}
}

func airChina() contract.Telephony {
	return contract.TelephonyFunc(func(designator string) (string, bool) {
		spoken, found := map[string]string{"CCA": "AIR CHINA", "DAL": "DELTA"}[designator]
		return spoken, found
	})
}

func callingDelivery(t *testing.T, callsign string, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(), Telephony: airChina(),
	})
	h.Telephony(airChina())
	h.Flight(contract.FlightView{ID: "flight-1", Callsign: callsign, ActiveFrequencyHz: deliveryChannel})
	return h
}

// The transcriber writes AIR CHINA as one word, and Delivery asked CCA858 to
// verify a callsign it had just said. Ground was taught this in #942.
func TestATelephonyWrittenAsOneWordIsTheSameCallsign(t *testing.T) {
	h := callingDelivery(t, "CCA858", requestingAs("airchina 858"))
	result, err := h.Pilot(context.Background(), "delivery, airchina 858, IFR to CYYZ")
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.False(t, refused, "the pilot said their own callsign")
	require.NotNil(t, result.Transmission)
	assert.True(t, strings.HasPrefix(result.Transmission.Text, "Air China eight fifty-eight, cleared to"),
		result.Transmission.Text)

	for _, claimed := range []string{"airchina 859", "chinaeastern 858", "china 858"} {
		h := callingDelivery(t, "CCA858", requestingAs(claimed))
		result, err := h.Pilot(context.Background(), "delivery, "+claimed+", IFR to CYYZ")
		require.NoError(t, err)
		_, _, refused := identityRefused(t, result)
		assert.True(t, refused, claimed)
	}
}

// A taxiway Delta before the callsign is not the callsign, and does not hide
// it: the model kept "Delta" and the number is after the second one (#1122).
func TestTheOperatorsNameIsReadWhereverItIsSaid(t *testing.T) {
	ask := "delivery, at Delta three, IFR to CYYZ, Delta twenty-nine eighty-eight"
	h := callingDelivery(t, "DAL2988", requestingAs("Delta"))
	result, err := h.Pilot(context.Background(), ask)
	require.NoError(t, err)
	_, _, refused := identityRefused(t, result)
	assert.False(t, refused, "the pilot said their own callsign")

	// The same words from any other Delta are still somebody else's.
	h = callingDelivery(t, "DAL2977", requestingAs("Delta"))
	result, err = h.Pilot(context.Background(), ask)
	require.NoError(t, err)
	_, _, refused = identityRefused(t, result)
	assert.True(t, refused)
}

// Both hold for a readback, which accepts the clearance.
func TestAReadbackEndingInTheCallsignAcceptsTheClearance(t *testing.T) {
	for _, tc := range []struct {
		callsign, claimed, ending string
		accepted                  bool
	}{
		{"CCA858", "airchina 858", "airchina 858", true},
		{"CCA858", "airchina 859", "airchina 859", false},
		{"DAL2988", "Delta", "holding at Delta three, Delta twenty-nine eighty-eight", true},
		{"DAL2988", "Delta", "holding at Delta three, Delta twenty-nine seventy-seven", false},
	} {
		t.Run(tc.ending, func(t *testing.T) {
			model := &speaking{turns: []judgementStub{{
				Intent: "clearance_request", Confidence: 0.95,
				Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"},
			}}}
			h := callingDelivery(t, tc.callsign, model)
			_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
			read := correctReadback(clearance)
			read.Slots["callsign"] = tc.claimed
			model.turns = append(model.turns, read)

			_, err := h.Pilot(context.Background(), "cleared as filed, squawk "+clearance.Squawk+", "+tc.ending)
			require.NoError(t, err)
			assert.Equal(t, tc.accepted, deliveryState(t, h).Clearance.ReadBack)
		})
	}
}
