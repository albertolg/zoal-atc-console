package dashboard

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

// PublishedChart answers the dashboard's chart from the dataset: the airports
// in view, fewer the further out the map is.
type PublishedChart struct {
	Dataset *navdata.Dataset
}

// Zoom thresholds, in Leaflet's levels: 5 is a country, 8 a terminal area, 10
// an approach.
const (
	// Airports were the clutter: a country's worth of rings covered the map,
	// so they wait until a region is in view.
	chartMajorAirportsFrom = 7
	chartAllAirportsFrom   = 11
	chartHelipadsFrom      = 13
	chartMaxPerKind        = 1500
)

func (c *PublishedChart) Chart(ctx context.Context, box dashboard.Box) (dashboard.Chart, error) {
	var chart dashboard.Chart
	if box.North <= box.South {
		return chart, nil
	}
	if err := c.airports(ctx, box, &chart); err != nil {
		return chart, err
	}
	return chart, nil
}

// helipadOrSeaplaneBase is how apt.dat names them: "[H] Longquanyi Luodai",
// "[S] Vancouver Harbour".
func helipadOrSeaplaneBase(name string) bool {
	name = strings.TrimSpace(name)
	return strings.HasPrefix(name, "[H]") || strings.HasPrefix(name, "[S]") || strings.HasPrefix(name, "[X]")
}

// airports adds the fields in view: none zoomed out, the major ones over a
// region, every field over an approach.
func (c *PublishedChart) airports(ctx context.Context, box dashboard.Box, chart *dashboard.Chart) error {
	if box.Zoom < chartMajorAirportsFrom {
		return nil
	}
	airports, err := c.Dataset.Airports(ctx)
	if err != nil {
		return err
	}
	for _, airport := range airports {
		if !box.Contains(airport.LatitudeDeg, airport.LongitudeDeg) {
			continue
		}
		if !airport.HasSurface && box.Zoom < chartAllAirportsFrom {
			continue
		}
		if helipadOrSeaplaneBase(airport.Name) && box.Zoom < chartHelipadsFrom {
			continue
		}
		chart.Airports = append(chart.Airports, dashboard.ChartAirport{
			ICAO: airport.ICAO, Name: airport.Name, Major: airport.HasSurface,
			Latitude: airport.LatitudeDeg, Longitude: airport.LongitudeDeg,
		})
		if len(chart.Airports) >= chartMaxPerKind {
			return nil
		}
	}
	return nil
}
