package dashboard

import "context"

// Chart is what a radar draws under the traffic for the part of the world in
// view: the airports, thinned by zoom to limit the number of labels. Navaids
// and waypoints are left out because they would cover the map.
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

// Chart is what is drawn under the traffic in the box in view. Without a chart
// source it is empty, not an error.
func (d *Dashboard) Chart(ctx context.Context, box Box) (Chart, error) {
	if d.config.Charts == nil {
		return Chart{}, nil
	}
	return d.config.Charts.Chart(ctx, box)
}
