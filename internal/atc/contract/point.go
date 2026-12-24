package contract

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Position is where each of these is.
func (a *Airport) Position() geo.Point       { return geo.At(a.LatitudeDeg, a.LongitudeDeg) }
func (l *Localizer) Position() geo.Point     { return geo.At(l.LatitudeDeg, l.LongitudeDeg) }
func (f *Fix) Position() geo.Point           { return geo.At(f.LatitudeDeg, f.LongitudeDeg) }
func (s *AircraftState) Position() geo.Point { return geo.At(s.LatitudeDeg, s.LongitudeDeg) }
func (n *SurfaceNode) Position() geo.Point   { return geo.At(n.LatitudeDeg, n.LongitudeDeg) }
func (e *RunwayEnd) Position() geo.Point     { return geo.At(e.LatitudeDeg, e.LongitudeDeg) }
func (t *Track) Position() geo.Point         { return geo.At(t.LatitudeDeg, t.LongitudeDeg) }

// Ahead is where the aircraft will be after flying for elapsed on its heading
// at its groundspeed.
func (s *AircraftState) Ahead(elapsed time.Duration) geo.Point {
	position := s.Position()
	return position.Ahead(s.HeadingDeg, s.GroundspeedKts, elapsed)
}
