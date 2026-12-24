package ground_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func airChinaTelephony() contract.Telephony {
	return contract.TelephonyFunc(func(designator string) (string, bool) {
		return "AIR CHINA", designator == "CCA"
	})
}

// Out of Sydney, CCA858 asked for a taxi three times and was told "verify
// callsign" twice (G73). Once the model kept "China 858" of "Sydney Grand Air
// China 858", taking "Grand Air" for the facility; once the transcriber wrote
// the telephony as one word, "airchina 858". Both are the pilot saying their
// own callsign, and the third, "Air China 858", always was.
func TestAirChinaIsHeardHoweverTheCallsignCameBack(t *testing.T) {
	for _, call := range []struct{ said, claimed string }{
		{"Sydney Grand Air China 858, Request Taxi to RWY 16R.", "China 858"},
		{"Request taxi to RWY 16R/ airchina 858.", "airchina 858"},
		{"Air China 858 requires taxi to RWY 16R.", "Air China 858"},
	} {
		t.Run(call.claimed, func(t *testing.T) {
			h := airChinaAtTheGate(t, call.claimed)
			result, err := h.Pilot(context.Background(), call.said)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission, result.NoActionReason)
			assert.True(t, strings.HasPrefix(result.Transmission.Text, "Air China eight fifty-eight, taxi to runway two five"),
				result.Transmission.Text)
		})
	}
}

// A piece of the callsign is only the pilot's when the transmission says the
// whole of it: "China 858" in a call that never says Air China is somebody
// else, and gets "verify callsign".
func TestAPieceOfTheCallsignAloneIsStillVerified(t *testing.T) {
	h := airChinaAtTheGate(t, "China 858")
	result, err := h.Pilot(context.Background(), "Ground, China 858, request taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify callsign")
}

func airChinaAtTheGate(t *testing.T, claimed string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.95, map[string]string{"destination": "runway 25", "callsign": claimed}),
		Surfaces: surfaces(), Stations: stations(), Telephony: airChinaTelephony(),
	}))
	require.NoError(t, err)
	h.Telephony(airChinaTelephony())
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.Flight(contract.FlightView{ID: "flight-1", Callsign: "CCA858", ActiveFrequencyHz: groundChannel})
	h.World(at("gate12"))
	return h
}
