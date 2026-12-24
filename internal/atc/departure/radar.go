package departure

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The geometry a radar controller works in: how far, which way, and where that
// falls on the clock face of an aircraft that is pointing somewhere.

const metersPerNauticalMile = 1852.0

type relative = contract.Relative

// see describes a place from the aircraft's point of view.
func see(ownship contract.AircraftState, latitude, longitude float64) relative {
	return ownship.See(geo.At(latitude, longitude))
}

// nearest is the traffic worth calling: the closest target inside the bounds
// this controller works to, that this aircraft has not already been told about.

// requestedAltitude is the altitude the pilot asked for, in feet.
//
// It is bounded and rounded to nothing: an altitude that is not a whole hundred
// feet inside the band aircraft actually fly in is a transcription rather than
// a request, and Departure asks again instead of assigning it.
func requestedAltitude(spoken string) (int, bool) {
	return contract.SaidFeet(spoken, altitudeFloorFt, altitudeCeilingFt)
}
