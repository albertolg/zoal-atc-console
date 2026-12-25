package oceanic

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Oceanic's transmissions instruct, as data (contract/uplink.go), by the
// rule spokenLevel says a level with: a flight level from eighteen thousand.

const maintainWithinFt = 300

// elements is a level assigned, from where the aircraft is.
func (l *Level) elements(input contract.Input) []contract.Element {
	if l.AltitudeFt <= 0 {
		return nil
	}
	altitude := contract.FeetOf(l.AltitudeFt)
	if l.AltitudeFt >= 18000 {
		altitude = contract.FlightLevelOf(l.AltitudeFt / 100)
	}
	observed := input.World.Ownship.AltitudeFtMSL
	switch {
	case observed > 0 && math.Abs(observed-float64(l.AltitudeFt)) < maintainWithinFt:
		return []contract.Element{contract.Maintain(altitude)}
	case observed > 0 && float64(l.AltitudeFt) < observed:
		return []contract.Element{contract.Descend(altitude)}
	}
	// Up, or with no altitude reported. Most oceanic level requests are climbs,
	// so that is the default.
	return []contract.Element{contract.Climb(altitude)}
}
