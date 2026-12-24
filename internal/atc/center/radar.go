package center

import (
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const metersPerNauticalMile = 1852.0

type relative struct {
	distanceNM float64
	clock      int
}

func see(ownship contract.AircraftState, latitude, longitude float64) relative {
	ownshipPosition := ownship.Position()
	east, north := ownshipPosition.OffsetMeters(geo.At(latitude, longitude))
	bearing := math.Atan2(east, north) * 180 / math.Pi
	if bearing < 0 {
		bearing += 360
	}
	return relative{
		distanceNM: math.Hypot(east, north) / metersPerNauticalMile,
		clock:      geo.ClockPosition(bearing, ownship.HeadingDeg),
	}
}

// nearest is the traffic worth calling: the closest target inside the bounds
// this controller works to, that this aircraft has not already been told about.
// Enroute the bounds are wider than a terminal controller's, because aircraft
// are faster and further apart out here.
func nearest(state State, input contract.Input) (contract.Track, relative, bool) {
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
		if state.Called(track.ID) || alerted(state, track.ID) || !trackPosition.Usable() {
			// Called already, or alerted about (an alert also marks the track
			// called, so this holds after the encounter ends): out of
			// Cincinnati a CRJ2 was a traffic alert at 01:02:20 and then
			// "traffic, two o'clock, six miles" eight seconds later, as if it
			// were news (C51).
			continue
		}
		if track.AltitudeFtMSL > 0 &&
			math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL) > trafficFt {
			continue
		}
		seen := see(ownship, track.LatitudeDeg, track.LongitudeDeg)
		if seen.distanceNM > trafficNM {
			continue
		}
		if !found || seen.distanceNM < where.distanceNM {
			closest, where, found = track, seen, true
		}
	}
	return closest, where, found
}

// requestedAltitude is the level the pilot asked for, in feet, bounded so a
// transcription is not mistaken for a request.
func requestedAltitude(spoken string) (int, bool) {
	var digits strings.Builder
	for _, char := range spoken {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}
	if digits.Len() == 0 {
		return 0, false
	}
	if digits.Len() > 7 {
		return 0, false
	}
	feet := 0
	for _, char := range digits.String() {
		feet = feet*10 + int(char-'0')
	}
	feet = flightLevelAsFeet(feet)
	if feet > altitudeCeilingFt || feet < altitudeFloorFt || feet%100 != 0 {
		return 0, false
	}
	return feet, true
}

// flightLevelAsFeet reads a flight level written the two ways a slot gets it
// wrong: as the bare level ("150"), and multiplied by a thousand rather than a
// hundred ("150000"). Out of Hanoi "climb, flight level, 150" came back as
// 150000 feet, was refused as no altitude, and the pilot was asked to say the
// level they had just said (C69). Neither is a height anything flies at, so
// reading them as the level is not a guess about which one was meant.
func flightLevelAsFeet(value int) int {
	switch {
	case value >= 10 && value <= 600 && value%5 == 0:
		return value * 100
	case value >= 100000 && value <= 600000 && value%5000 == 0:
		return value / 10
	}
	return value
}

// wrongDirection reports whether an altitude is the wrong one for the way the
// aircraft is going.
//
// FAA JO 7110.65 4-5-2 assigns odd thousands to aircraft on a magnetic course
// of 0 through 179 and even thousands to 180 through 359. Below three
// thousand feet the rule does not apply, and above flight level four one zero
// it is a different table this controller has not implemented. Where the
// course is magnetic the rule is applied as written. Where it is only true —
// no variation is installed — it is not applied near due north or south,
// where the two can disagree about which half of the compass the aircraft is
// in: at Ottawa that is thirteen degrees.
func wrongDirection(altitudeFt int, course flightCourse) bool {
	if altitudeFt <= hemisphericFloorFt || altitudeFt > hemisphericCeilingFt {
		return false
	}
	degrees := math.Mod(math.Mod(course.deg, 360)+360, 360)
	if !course.magnetic && (degrees < magneticMarginDeg || degrees > 360-magneticMarginDeg ||
		math.Abs(degrees-180) < magneticMarginDeg) {
		return false
	}
	odd := (altitudeFt/1000)%2 == 1
	eastbound := degrees < 180
	return eastbound != odd
}

// within reports whether an aircraft is inside a range of a field.
//
// Great-circle enough for the job: the two decisions it makes are measured in
// tens of miles and nothing is separated by it.
func within(ownship contract.AircraftState, field contract.Airport, rangeNM float64) bool {
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		return false
	}
	if ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0 {
		return false
	}
	ownshipPosition := ownship.Position()
	return ownshipPosition.DistanceNM(field.Position()) <= rangeNM
}
