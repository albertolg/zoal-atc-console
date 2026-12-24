package approach

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The altimeter an arrival lands on.
//
// Into Kennedy BSC16 was taken from 16,600 feet to three thousand, vectored,
// and cleared for the ILS 31L without once hearing an altimeter (A62). An
// approach controller gives it, and where depends on the state:
//   - FAA: on initial contact or as soon as possible after, with the approach
//     information, to every arrival at least once (FAA JO 7110.65 2-7-1,
//     4-7-10): "radar contact, … altimeter three zero one two". It is
//     information rather than an instruction, and no readback is required.
//   - Canada says it the same way (ATC MANOPS 562).
//   - ICAO and the UK give it with the first clearance to an altitude, which
//     is where the aircraft changes from the standard setting to QNH: "descend
//     to altitude three thousand feet, QNH one zero one three" (Doc 4444
//     6.5.2, CAP 413). It is read back (Doc 4444 4.5.7.5.1), so it goes into
//     the phrase the readback is checked against.
//
// The value is the field's own observation, in the unit it reported in, and
// nothing is said where there is no fresh one. If there was none at the
// identification it is given on its own the first time one is there to give.

type altimeterGiven struct {
	Setting string `json:"setting"`
}

// altimeterReading is the field's altimeter as it is said, and as it is
// recorded.
func (m *Module) altimeterReading(ctx context.Context, input contract.Input) (contract.Words, string, bool) {
	observation, fresh := m.observed(ctx, input)
	if !fresh {
		return nil, "", false
	}
	switch observation.AltimeterUnit {
	case contract.PressureHPa:
		if observation.AltimeterHPa > 0 {
			setting := strconv.Itoa(int(math.Round(observation.AltimeterHPa)))
			return line("qnh", "digits", digits(setting)), setting + " hPa", true
		}
	default:
		if observation.AltimeterInHg > 0 {
			setting := fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100)))
			return line("altimeter", "digits", digits(setting)), setting + " inHg", true
		}
	}
	return nil, "", false
}

// giveAltimeter is the altimeter said on its own, to an identified arrival
// that has not had it, once there is an observation to give. Under ICAO it
// waits for the aircraft to be cleared to an altitude: above the transition
// level it flies the standard setting.
func (m *Module) giveAltimeter(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.AltimeterGiven || !state.Identified || state.HandedTo != "" {
		return contract.Outcome{}, false, nil
	}
	field := m.airportFor(ctx, input)
	if field.Standard().ICAOFamily() {
		assigned, known := assignedLevel(state)
		if !known || field.FlightLevel(float64(assigned)) {
			return contract.Outcome{}, false, nil
		}
	}
	words, setting, known := m.altimeterReading(ctx, input)
	if !known {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventAltimeterGiven, altimeterGiven{Setting: setting})
	outcome, err := rec.speak(input, contract.CategoryAdvisory, address(input.Flight.Callsign, then(words, ".")))
	return outcome, true, err
}
