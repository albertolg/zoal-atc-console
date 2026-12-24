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

func deltaTelephony() contract.Telephony {
	return contract.TelephonyFunc(func(designator string) (string, bool) {
		return "DELTA", designator == "DAL"
	})
}

// DAL114 asked Ground for a taxi as "Delta Alpha Lima 114" and as "Delta 114".
// Both are its callsign, and the taxi goes out to it the way it is said.
func TestAGroundTaxiToAnAirlineCallsignSaidAsItsTelephony(t *testing.T) {
	for _, claimed := range []string{"Delta 114", "Delta Alpha Lima 114"} {
		t.Run(claimed, func(t *testing.T) {
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model:    judging("taxi_request", 0.95, map[string]string{"destination": "runway 25", "callsign": claimed}),
				Surfaces: surfaces(), Stations: stations(), Telephony: deltaTelephony(),
			}))
			require.NoError(t, err)
			h.Telephony(deltaTelephony())
			h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
			h.Tune(groundChannel)
			h.Flight(contract.FlightView{ID: "flight-1", Callsign: "DAL114", ActiveFrequencyHz: groundChannel})
			h.World(at("gate12"))

			result, err := h.Pilot(context.Background(), "ground, "+claimed+", taxi runway two five")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.True(t, strings.HasPrefix(result.Transmission.Text, "Delta one fourteen, taxi to runway two five"),
				result.Transmission.Text)
		})
	}
}

// A taxiway can share its name with the operator's telephony. Into Toronto
// DAL2988 read back a taxi "via Delta Romeo, Delta, Delta three, ..." ending
// with its callsign, and Ground read the first Delta as the operator, missed
// the callsign at the end, and asked it to verify its callsign on every
// readback for the rest of the session (#1122).
func TestATaxiwayNamedLikeTheOperatorDoesNotHideTheCallsign(t *testing.T) {
	for name, tc := range map[string]struct {
		said    string
		correct bool
	}{
		"callsign after the taxiways": {
			said:    "taxi to runway zero seven via delta romeo, delta, delta three, charlie alpha, hold short of runway zero seven, delta twenty-nine eighty-eight",
			correct: true,
		},
		"taxiways and no callsign": {
			said:    "taxi to runway zero seven via delta romeo, delta, delta three, charlie alpha, hold short of runway zero seven",
			correct: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			model := &speaking{turns: []judgementStub{
				{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
				{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
					"destination": "runway 07", "route": "charlie alpha", "hold_short": "07",
				}},
			}}
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model: model, Surfaces: surfaces(), Stations: stations(), Telephony: deltaTelephony(),
			}))
			require.NoError(t, err)
			h.Telephony(deltaTelephony())
			h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
			h.Tune(groundChannel)
			h.Flight(contract.FlightView{ID: "flight-1", Callsign: "DAL2988", ActiveFrequencyHz: groundChannel})
			h.World(at("gate12"))

			_, err = h.Pilot(context.Background(), "ground, delta twenty-nine eighty-eight, taxi runway zero seven")
			require.NoError(t, err)
			result, err := h.Pilot(context.Background(), tc.said)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			if tc.correct {
				assert.Equal(t, "Delta twenty-nine eighty-eight, readback correct.", result.Transmission.Text)
				assert.True(t, groundState(t, h).Taxi.ReadBack)
				return
			}
			assert.Contains(t, result.Transmission.Text, "verify callsign")
			assert.False(t, groundState(t, h).Taxi.ReadBack)
		})
	}
}

// Out of Rome DLH2AM pressed its readback and then "holding position,
// Lufthansa two Alfa Mike", and Ground answered every one "verify callsign":
// the controller spells A as "Alfa" and knew only "alpha" when it was said
// back, and a press carries no callsign read by the model to fall back on.
func TestAPressedReadbackUnderACallsignWithAnAlfaIsAccepted(t *testing.T) {
	lufthansa := contract.TelephonyFunc(func(designator string) (string, bool) {
		return "LUFTHANSA", designator == "DLH"
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
	}}
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Surfaces: surfaces(), Stations: stations(), Telephony: lufthansa,
	}))
	require.NoError(t, err)
	h.Telephony(lufthansa)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.Flight(contract.FlightView{ID: "flight-1", Callsign: "DLH2AM", ActiveFrequencyHz: groundChannel})
	h.World(at("gate12"))

	_, err = h.Pilot(t.Context(), "ground, taxi runway zero seven")
	require.NoError(t, err)
	require.NoError(t, h.Played(t.Context()))
	key, owed := h.ReadbackKey(t.Context())
	require.True(t, owed)

	result, err := h.Press(t.Context(), key)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "Lufthansa two Alfa Mike, readback correct.", result.Transmission.Text)
	assert.True(t, groundState(t, h).Taxi.ReadBack)
}
