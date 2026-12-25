package approach

import (
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The geometry a radar controller works in: distance, bearing and clock
// position.

const (
	metersPerDegreeLatitude = 111_320.0
	metersPerNauticalMile   = 1852.0
)

type relative = contract.Relative

// see describes a place from the aircraft's point of view.
func see(ownship contract.AircraftState, latitude, longitude float64) relative {
	return ownship.See(geo.At(latitude, longitude))
}

// compassPoints are the eight points of contract.CompassPoint, in order round
// the compass.
var compassPoints = []string{"north", "northeast", "east", "southeast",
	"south", "southwest", "west", "northwest"}

// sameDirection reports whether a direction a pilot said matches one the
// console measured. Adjacent points count, because pilots round their
// position: an aircraft northeast of the field may call itself north of it.
func sameDirection(reported, observed string) bool {
	reported = strings.ToLower(strings.TrimSpace(reported))
	if reported == "" {
		return true
	}
	reported = strings.ReplaceAll(reported, "-", "")
	reported = strings.ReplaceAll(reported, " ", "")
	for index, point := range compassPoints {
		if point != observed {
			continue
		}
		for _, offset := range []int{-1, 0, 1} {
			neighbour := compassPoints[(index+offset+len(compassPoints))%len(compassPoints)]
			if strings.Contains(reported, neighbour) {
				return true
			}
		}
		return false
	}
	return false
}

// nearest is the traffic worth calling: the closest airborne target inside the
// distance and altitude bounds that this aircraft has not already been told
// about. Worth reports whether it will come closer than the minima, which is
// what makes it traffic (FAA JO 7110.65 2-1-21). An aircraft on the ground is
// Tower's and Ground's, though its altitude can be close to that of an arrival
// low on final.
func nearest(state State, input contract.Input, worth func(contract.Track) bool) (contract.Track, relative, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.Track{}, relative{}, false
	}
	var closest contract.Track
	var where relative
	found := false
	for _, track := range input.World.Tracks {
		trackPosition := track.Position()
		if track.OnGround || state.Called(track.ID) || !trackPosition.Usable() {
			continue
		}
		if track.AltitudeFtMSL > 0 &&
			math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL) > trafficFt {
			continue
		}
		seen := see(ownship, track.LatitudeDeg, track.LongitudeDeg)
		if seen.DistanceNM > trafficNM || !worth(track) {
			continue
		}
		if !found || seen.DistanceNM < where.DistanceNM {
			closest, where, found = track, seen, true
		}
	}
	return closest, where, found
}

// number reads a value a pilot spoke, in whatever units they used, as digits.
func number(spoken string) (int, bool) {
	var digits strings.Builder
	for _, char := range spoken {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}
	if digits.Len() == 0 {
		return 0, false
	}
	value := 0
	for _, char := range digits.String() {
		value = value*10 + int(char-'0')
		if value > 100000 {
			return 0, false
		}
	}
	return value, true
}

// reportedAltitude bounds what this controller will record as an altitude
// somebody else assigned.
func reportedAltitude(spoken string) (int, bool) {
	feet, ok := number(spoken)
	if !ok || feet < 100 || feet > 60000 || feet%100 != 0 {
		return 0, false
	}
	return feet, true
}
