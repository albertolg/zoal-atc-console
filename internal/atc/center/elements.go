package center

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Center's transmissions instruct, as data (contract/uplink.go). Each is
// built from the record the words were built from, by the same rule: a level
// is a flight level from flightLevelFloorFt up, as spokenAltitude says it.

const maintainWithinFt = 300

// levelElement is a level from where the aircraft is.
func levelElement(input contract.Input, feet int) contract.Element {
	altitude := contract.FeetOf(feet)
	if feet >= flightLevelFloorFt {
		altitude = contract.FlightLevelOf(feet / 100)
	}
	observed := input.World.Ownship.AltitudeFtMSL
	switch {
	case observed > 0 && math.Abs(observed-float64(feet)) < maintainWithinFt:
		return contract.Maintain(altitude)
	case observed > 0 && float64(feet) > observed:
		return contract.Climb(altitude)
	}
	return contract.Descend(altitude)
}

// elements is an assignment: its level, crossed at a fix where it is a
// crossing restriction.
func (a *Assignment) elements(input contract.Input) []contract.Element {
	if a.AltitudeFt <= 0 {
		return nil
	}
	level := levelElement(input, a.AltitudeFt)
	level.Fix = a.Crossing
	return []contract.Element{level}
}

// arrivalElements and descendViaElements carry the landing runway the arrival
// was cleared for, where the words named it (as the runway or as the direction
// landing), because an arrival that publishes its legs
// only per runway transition has no legs to fly without one: BOXUM7 into
// Toronto has no common route, and POE420 read "descend via the BOXUM seven
// arrival, expect runway three three left" back and climbed on to FL390.
func arrivalElements(procedure, limit, runway string) []contract.Element {
	return []contract.Element{{Kind: contract.ElementClearedArrival, Procedure: procedure, Fix: limit, Runway: runway}}
}

func descendViaElements(procedure, runway string) []contract.Element {
	return []contract.Element{{Kind: contract.ElementDescendVia, Procedure: procedure, Runway: runway}}
}
