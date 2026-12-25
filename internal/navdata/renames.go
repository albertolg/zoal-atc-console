package navdata

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An airport the world has renamed is still filed under its old identifier in
// the simulator's scenery, because apt.dat is not part of a navigation cycle.
// The cycle, its atc.dat, the weather service and the timetable all use the new
// one. Joined on the identifier alone the field would split in two, its runways
// under the old name and the TRACON that works it under the new.
//
// So the field takes the cycle's identifier and keeps the old one as Former, so
// that the simulator's own reports of where an aircraft is still find it.

// renameReachNM is how close a cycle's airport must be to a scenery airport to
// be the same field. A renamed airport has not moved, so the two reference
// points nearly coincide.
const renameReachNM = 0.5

// NavigraphAirport is one airport as the cycle publishes it.
type NavigraphAirport struct {
	Ident        string
	LatitudeDeg  float64
	LongitudeDeg float64
}

// ReadNavigraphAirports reads every airport the export publishes, with its
// reference point.
func ReadNavigraphAirports(ctx context.Context, path string) ([]NavigraphAirport, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("navdata: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(ident, ''), COALESCE(laty, 0), COALESCE(lonx, 0) FROM airport`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []NavigraphAirport
	for rows.Next() {
		var airport NavigraphAirport
		if err := rows.Scan(&airport.Ident, &airport.LatitudeDeg, &airport.LongitudeDeg); err != nil {
			return nil, fmt.Errorf("navdata: read %s: %w", path, err)
		}
		airport.Ident = strings.ToUpper(strings.TrimSpace(airport.Ident))
		if airport.Ident != "" {
			out = append(out, airport)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	return out, nil
}

// RenamedAirports finds the scenery airports the cycle publishes under another
// identifier, and returns the cycle's identifier for each by its old one.
//
// A pair is a rename only when the cycle's identifier is unknown to the
// scenery, the scenery's is unknown to the cycle, the two reference points are
// within renameReachNM, the scenery airport has a runway (a heliport beside a
// new airport is not that airport), neither has any other candidate, and the
// cycle's identifier is an ICAO location indicator. Otherwise they stay two
// airports.
func RenamedAirports(published []NavigraphAirport, airports map[string]*Airport) map[string]string {
	inCycle := make(map[string]bool, len(published))
	for _, airport := range published {
		inCycle[airport.Ident] = true
	}
	// The scenery airports the cycle does not know, bucketed by whole degree
	// so each cycle airport looks at its own neighbourhood only.
	type cell struct{ lat, lon int }
	cellOf := func(latitude, longitude float64) cell {
		return cell{int(math.Floor(latitude)), int(math.Floor(longitude))}
	}
	orphans := map[cell][]*Airport{}
	for ident, airport := range airports {
		if inCycle[ident] || len(airport.Surface.Runways) == 0 ||
			!usableReference(airport.LatitudeDeg, airport.LongitudeDeg) {
			continue
		}
		key := cellOf(airport.LatitudeDeg, airport.LongitudeDeg)
		orphans[key] = append(orphans[key], airport)
	}

	matches := map[string][]string{} // scenery identifier -> cycle identifiers
	candidates := map[string][]string{}
	for _, airport := range published {
		if airports[airport.Ident] != nil || !usableReference(airport.LatitudeDeg, airport.LongitudeDeg) {
			continue
		}
		home := cellOf(airport.LatitudeDeg, airport.LongitudeDeg)
		for dLat := -1; dLat <= 1; dLat++ {
			for dLon := -1; dLon <= 1; dLon++ {
				for _, scenery := range orphans[cell{home.lat + dLat, home.lon + dLon}] {
					if (&geo.Point{LatitudeDeg: airport.LatitudeDeg, LongitudeDeg: airport.LongitudeDeg}).
						DistanceNM(geo.Point{LatitudeDeg: scenery.LatitudeDeg, LongitudeDeg: scenery.LongitudeDeg}) > renameReachNM {
						continue
					}
					candidates[airport.Ident] = append(candidates[airport.Ident], scenery.ICAO)
					matches[scenery.ICAO] = append(matches[scenery.ICAO], airport.Ident)
				}
			}
		}
	}
	renames := map[string]string{}
	for current, sceneries := range candidates {
		if len(sceneries) != 1 || len(matches[sceneries[0]]) != 1 || !locationIndicator(current) {
			continue
		}
		renames[sceneries[0]] = current
	}
	return renames
}

// locationIndicator reports an ICAO location indicator: four letters. Only a
// field the cycle files under one is renamed, because that is the identifier
// the weather, the timetable and a filed plan use too. The cycle also files
// hundreds of fields under a national or local code that only the export uses.
func locationIndicator(ident string) bool {
	if len(ident) != 4 {
		return false
	}
	for _, r := range ident {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// RenameAirports files each renamed scenery airport under the cycle's
// identifier, keeping the old one in Former. The taxi diagram keeps the
// scenery's identifier, because it is the scenery's drawing and the cockpit
// finds the scenery to light by it.
func RenameAirports(airports map[string]*Airport, renames map[string]string) {
	formers := make([]string, 0, len(renames))
	for former := range renames {
		formers = append(formers, former)
	}
	sort.Strings(formers)
	for _, former := range formers {
		current := renames[former]
		airport := airports[former]
		if airport == nil || airports[current] != nil {
			continue
		}
		delete(airports, former)
		airport.ICAO = current
		airport.Former = append(airport.Former, former)
		airports[current] = airport
	}
}

func usableReference(latitude, longitude float64) bool {
	return latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180 &&
		(latitude != 0 || longitude != 0)
}
