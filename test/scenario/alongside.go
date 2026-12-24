package scenario

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Alongside puts another aircraft in the picture at a bearing and distance from
// the ownship, which is what a traffic advisory is measured from.
func Alongside(view contract.WorldView, id, aircraftType string, bearingDeg, miles, altitudeFt float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	ownship := view.Ownship
	view.Tracks = append(view.Tracks, contract.Track{
		ID: id, Class: contract.TrackParticipant, AircraftType: aircraftType,
		LatitudeDeg: ownship.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg: ownship.LongitudeDeg +
			meters*math.Sin(radians)/(111320*math.Cos(ownship.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt,
	})
	return view
}
