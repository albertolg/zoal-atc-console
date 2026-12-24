package dashboard

import "context"

// Chart is what a radar draws under the traffic for the part of the world in
// view: the airports, thinned by zoom so a whole continent is not ten
// thousand labels. Navaids and waypoints were tried and covered the map.
type Chart struct {
	Airports []ChartAirport `json:"airports"`
}

type ChartAirport struct {
	ICAO      string  `json:"icao"`
	Name      string  `json:"name,omitempty"`
	Latitude  float64 `json:"lat"`
	Longitude float64 `json:"lon"`
	// Major is a field with a taxi diagram: the ones shown zoomed out.
	Major bool `json:"major,omitempty"`
}

// Box is the part of the world in view.
type Box struct {
	South, West, North, East float64
	Zoom                     int
}

// Contains reports whether a point is in view, across the antimeridian too.
func (b *Box) Contains(latitude, longitude float64) bool {
	if latitude < b.South || latitude > b.North {
		return false
	}
	if b.West <= b.East {
		return longitude >= b.West && longitude <= b.East
	}
	return longitude >= b.West || longitude <= b.East
}

// Charts answers what is in view. Optional: without it the map shows borders,
// cities and traffic only.
type Charts interface {
	Chart(ctx context.Context, box Box) (Chart, error)
}

// Chart is what is drawn under the traffic in the box in view. Without a
// chart source it is empty rather than an error: the map still has borders,
// cities and traffic.
func (d *Dashboard) Chart(ctx context.Context, box Box) (Chart, error) {
	if d.config.Charts == nil {
		return Chart{}, nil
	}
	return d.config.Charts.Chart(ctx, box)
}
