package contract

import "context"

// The field a position works, looked up by the facility its station names.
//
// Each returns why there is none as a reason to record: a controller that
// cannot see its own field has to leave a record of that, because everything it
// declines to do afterwards follows from it. What it declines is the role's.

// AirportOf is the published airport a station works.
func AirportOf(ctx context.Context, airports Airports, station StationView) (Airport, string) {
	if airports == nil {
		return Airport{}, "no_airport_source"
	}
	if station.Facility == "" {
		return Airport{}, "station_names_no_airport"
	}
	airport, found, err := airports.Airport(ctx, station.Facility)
	if err != nil {
		return Airport{}, "airport_lookup_failed"
	}
	if !found {
		return Airport{}, "no_airport_record_for_" + station.Facility
	}
	return airport, ""
}

// SurfaceOf is the taxi diagram of the airport a station works.
func SurfaceOf(ctx context.Context, surfaces Surfaces, station StationView) (Surface, string) {
	if surfaces == nil {
		return Surface{}, "no_surface_source"
	}
	if station.Facility == "" {
		return Surface{}, "station_names_no_airport"
	}
	surface, found, err := surfaces.Surface(ctx, station.Facility)
	if err != nil {
		return Surface{}, "surface_lookup_failed"
	}
	if !found {
		return Surface{}, "no_diagram_for_" + station.Facility
	}
	return surface, ""
}
