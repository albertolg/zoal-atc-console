package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a flight level every aircraft is set to 29.92, so the Mode C readout is
// the level and the geometric altitude is not: on a high-pressure day the two
// can differ by hundreds of feet. Below the transition the display corrects the
// readout with the local altimeter.
func TestAFlightLevelIsTheReadoutAndAnAltitudeIsNot(t *testing.T) {
	for _, test := range []struct {
		name  string
		state contract.AircraftState
		// atFlightLevel is whether the controller assigned a level rather than
		// an altitude.
		atFlightLevel bool
		want          float64
	}{
		{
			name:          "a level, read as the level",
			state:         contract.AircraftState{AltitudeFtMSL: 37692, PressureAltitudeFt: 38000, PressureAltitudeKnown: true},
			atFlightLevel: true,
			want:          38000,
		}, {
			// Below the transition the aircraft is not flying a pressure
			// altitude, so the altitude the display shows is the one an
			// assigned altitude is compared with.
			name:          "an altitude, not a level",
			state:         contract.AircraftState{AltitudeFtMSL: 8200, PressureAltitudeFt: 8050, PressureAltitudeKnown: true},
			atFlightLevel: false,
			want:          8200,
		}, {
			// Without a pressure altitude the geometric one is all there is.
			name:          "a level with no pressure altitude reported",
			state:         contract.AircraftState{AltitudeFtMSL: 37692},
			atFlightLevel: true,
			want:          37692,
		}, {
			// Zero can be a real pressure altitude near sea level, so
			// PressureAltitudeKnown says whether one was sent.
			name:          "a pressure altitude of zero that the aircraft really sent",
			state:         contract.AircraftState{AltitudeFtMSL: 40, PressureAltitudeFt: 0, PressureAltitudeKnown: true},
			atFlightLevel: true,
			want:          0,
		}, {
			name:          "an aircraft on the ground at a field above the sea",
			state:         contract.AircraftState{AltitudeFtMSL: 572, OnGround: true},
			atFlightLevel: false,
			want:          572,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.state.ReadoutFt(test.atFlightLevel))
		})
	}
}
