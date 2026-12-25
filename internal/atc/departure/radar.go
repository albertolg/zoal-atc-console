package departure

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The geometry a radar controller works in: distance, direction and clock
// position relative to an aircraft's heading.

const metersPerNauticalMile = 1852.0

type relative = contract.Relative

// see describes a place from the aircraft's point of view.
func see(ownship contract.AircraftState, latitude, longitude float64) relative {
	return ownship.See(geo.At(latitude, longitude))
}

// requestedAltitude is the altitude the pilot asked for, in feet. One that is
// not a whole hundred feet between altitudeFloorFt and altitudeCeilingFt is
// taken as a transcription error, and Departure asks again.
func requestedAltitude(spoken string) (int, bool) {
	return contract.SaidFeet(spoken, altitudeFloorFt, altitudeCeilingFt)
}
