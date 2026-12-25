package navdata

import (
	"context"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The published dataset, as the facts a controller is given.
//
// These adapters convert and never decide: what a field is, and where a fix is,
// comes out of the file.

// ControllerFixes turns a name on a route into a place, from the simulator's
// own waypoint and navaid files. An identifier can name several points, so the
// one nearest the aircraft asking is returned.
func ControllerFixes(dataset *Dataset) contract.Fixes {
	if dataset == nil {
		return nil
	}
	return contract.FixesFunc(func(ctx context.Context, ident string, nearLatitude, nearLongitude float64) (contract.Fix, bool, error) {
		fix, found, err := dataset.Fix(ctx, ident, nearLatitude, nearLongitude)
		if err != nil || !found {
			return contract.Fix{}, false, err
		}
		return contract.Fix{
			Ident:       fix.Ident,
			LatitudeDeg: fix.LatitudeDeg, LongitudeDeg: fix.LongitudeDeg,
		}, true, nil
	})
}

// ControllerAirports is each field as a controller reads it.
func ControllerAirports(dataset *Dataset) contract.Airports {
	if dataset == nil {
		return nil
	}
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := dataset.Airport(ctx, icao)
		if err != nil || !found {
			return contract.Airport{}, false, err
		}
		// The field's own runways say where magnetic north is here, which is
		// what a controller needs to turn a course into a heading.
		variation, known := contract.MagneticVariation(airport.Surface.Runways)
		// The published model, where it is installed, is preferred: the painted
		// numbers agree with it only to about five degrees.
		if modelled, found, err := dataset.Variation(ctx, airport.LatitudeDeg, airport.LongitudeDeg); err != nil {
			return contract.Airport{}, false, err
		} else if found {
			variation, known = modelled, true
		}
		safe, err := dataset.SafeAltitudes(ctx, airport)
		if err != nil {
			return contract.Airport{}, false, err
		}
		return contract.Airport{
			ICAO: airport.ICAO, Name: plainName(airport.Name), City: airport.City,
			Country:     airport.Country,
			LatitudeDeg: airport.LatitudeDeg, LongitudeDeg: airport.LongitudeDeg,
			ElevationFt:          airport.ElevationFt,
			TransitionAltitudeFt: airport.TransitionAltFt,
			TransitionLevelFt:    airport.TransitionLevelFt,
			Procedures:           airport.Procedures,
			MagneticVariationDeg: variation, MagneticVariationKnown: known,
			SafeAltitudes: safe,
			Localizers:    airport.Localizers,
		}, true, nil
	})
}

// ControllerDeclination is the dataset's magnetic variation model.
func ControllerDeclination(dataset *Dataset) contract.Declination {
	if dataset == nil {
		return nil
	}
	return contract.DeclinationFunc(func(ctx context.Context, latitude, longitude float64) (float64, bool, error) {
		return dataset.Variation(ctx, latitude, longitude)
	})
}

// plainName is an airport's name without the mark X-Plane puts before a closed
// field's, a heliport's or a seaplane base's: "[S] Horseneck" is said
// "Horseneck".
func plainName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > 3 && name[0] == '[' && name[2] == ']' {
		return strings.TrimSpace(name[3:])
	}
	return name
}

// ControllerNearby is the dataset's fields around a point, nearest first.
//
// X-Plane marks a closed field, a heliport and a seaplane base in front of its
// name, and those are left out as nowhere to send an aeroplane.
func ControllerNearby(dataset *Dataset) contract.NearbyAirports {
	if dataset == nil {
		return nil
	}
	return contract.NearbyAirportsFunc(func(ctx context.Context, at geo.Point, withinNM float64) ([]contract.NearbyAirport, error) {
		airports, err := dataset.Airports(ctx)
		if err != nil {
			return nil, err
		}
		var near []contract.NearbyAirport
		for _, airport := range airports {
			if strings.HasPrefix(strings.TrimSpace(airport.Name), "[") {
				continue
			}
			if miles := at.DistanceNM(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)); miles <= withinNM {
				near = append(near, contract.NearbyAirport{ICAO: airport.ICAO, Name: airport.Name, DistanceNM: miles})
			}
		}
		sort.SliceStable(near, func(left, right int) bool { return near[left].DistanceNM < near[right].DistanceNM })
		return near, nil
	})
}
