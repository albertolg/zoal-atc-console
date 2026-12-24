package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Descending through another aircraft's level head on is still a loss: the
// vertical gap grows after the crossing, and that is the moment of passing,
// not two aircraft moving apart.
func TestDescendingThroughTrafficIsStillALoss(t *testing.T) {
	ownship := contract.AircraftState{LatitudeDeg: 40.7, LongitudeDeg: -73.9, AltitudeFtMSL: 6000, HeadingDeg: 90, GroundspeedKts: 210}
	point := geo.At(40.7, -73.9)
	ahead := point.Ahead(90, 300, 60*1e9)
	traffic := contract.Track{ID: "head-on", LatitudeDeg: ahead.LatitudeDeg, LongitudeDeg: ahead.LongitudeDeg,
		AltitudeFtMSL: 5000, GroundTrackDeg: 270, GroundspeedKts: 210}
	found, lost := lossWith(ownship, 3000, otherAircraft{Track: traffic, TargetFt: 5000}, alertHorizon)
	assert.True(t, lost)
	assert.LessOrEqual(t, found.After, imminentHorizon)
}
