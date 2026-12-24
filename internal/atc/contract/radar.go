package contract

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Relative is one target as it would be described to the pilot looking at it.
type Relative struct {
	DistanceNM float64
	// Clock is the target's position on the aircraft's own clock face, 1 to 12.
	Clock int
	// Bearing is the compass direction from the aircraft, as a point of the
	// compass rather than as degrees.
	Bearing string
}

// See describes a place from the aircraft's point of view.
//
// The clock face is relative to where the aircraft is pointing, which is why
// the heading is part of it: "two o'clock" means nothing without it, and a
// heading nobody reported would put the traffic in the wrong window.
func (s *AircraftState) See(there geo.Point) Relative {
	here := s.Position()
	bearing := here.BearingTo(there)
	return Relative{
		DistanceNM: here.DistanceNM(there),
		Clock:      geo.ClockPosition(bearing, s.HeadingDeg),
		Bearing:    CompassPoint(bearing),
	}
}

var compassPoints = []string{"north", "northeast", "east", "southeast",
	"south", "southwest", "west", "northwest"}

// CompassPoint is a bearing as one of eight points, because "north-northeast of
// the field" is not how anybody describes a position on a radio.
func CompassPoint(degrees float64) string {
	index := int(math.Round(math.Mod(degrees+360, 360)/45)) % len(compassPoints)
	return compassPoints[index]
}
