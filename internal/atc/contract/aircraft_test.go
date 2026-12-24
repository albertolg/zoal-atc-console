package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a flight level every aircraft is set to 29.92, so the Mode C readout is
// the level and the geometric altitude is not. Below them the display corrects
// the readout with the local altimeter. Comparing the two is the mistake this
// is for: at FL380 on a cold day with high pressure an aircraft on standard was
// 37,692 feet above the sea, Center saw it 308 feet low, and asked it to verify
// its altimeter and climb to the level it was already at, over and over.
func TestAFlightLevelIsTheReadoutAndAnAltitudeIsNot(t *testing.T) {
	for _, test := range []struct {
		name  string
		state contract.AircraftState
		// atFlightLevel is whether the controller assigned a level or an
		// altitude, which is the question the aircraft cannot answer.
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
			// No pressure altitude reported, so the old reading is the only
			// one there is.
			name:          "a level with no pressure altitude reported",
			state:         contract.AircraftState{AltitudeFtMSL: 37692},
			atFlightLevel: true,
			want:          37692,
		}, {
			// A pressure altitude of zero near sea level on a high-pressure day
			// is real, and PressureAltitudeKnown is what says the aircraft sent
			// one rather than the simulator sending none.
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
