package navdata

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Dataset is the read side: the active manifest, plus whatever chunks this
// process has needed so far.
//
// The local cache is disposable and per process on purpose. Chunks are
// immutable and addressed by a dataset ID that changes whenever anything about
// the data changes, so a cached chunk can never go stale: it can only belong to
// a dataset nobody is using any more.
type Dataset struct {
	store    Store
	manifest Manifest

	mutex      sync.RWMutex
	airports   map[string]*Airport
	index      *airportIndex
	navigation *Navigation
	// safe is the navigation chunk's sector altitudes by airport, indexed once
	// because a controller asks for an airport on every activation.
	safe map[string][]MinimumSafeAltitude
	// offRoute is the navigation chunk's grid minimum by degree square,
	// indexed once for the same reason.
	offRoute map[[2]int]int
}

// Open loads the active dataset's manifest.
func Open(ctx context.Context, store Store) (*Dataset, error) {
	if store == nil {
		return nil, fmt.Errorf("navdata: dataset store is required")
	}
	datasetID, found, err := store.Active(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("navdata: no active dataset; build one with -xplane")
	}
	return OpenDataset(ctx, store, datasetID)
}

// OpenDataset loads one dataset by ID.
func OpenDataset(ctx context.Context, store Store, datasetID string) (*Dataset, error) {
	manifest, found, err := store.Manifest(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("navdata: dataset %s is not stored", datasetID)
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	return &Dataset{store: store, manifest: manifest, airports: map[string]*Airport{}}, nil
}

// Manifest describes what this dataset is.
func (d *Dataset) Manifest() Manifest { return d.manifest }

// Airport loads one airport, from the local cache when it has been asked for
// before.
func (d *Dataset) Airport(ctx context.Context, icao string) (*Airport, bool, error) {
	key := strings.ToUpper(strings.TrimSpace(icao))
	if key == "" {
		return nil, false, nil
	}
	d.mutex.RLock()
	cached, hit := d.airports[key]
	d.mutex.RUnlock()
	if hit {
		return cached, cached != nil, nil
	}

	ref, described := d.manifest.Chunk(KindAirports, key)
	if !described {
		// The simulator's scenery may still call a renamed field by its old
		// identifier (renames.go).
		current, err := d.CurrentAirport(ctx, key)
		if err != nil {
			return nil, false, err
		}
		if current == key {
			d.remember(key, nil)
			return nil, false, nil
		}
		airport, found, err := d.Airport(ctx, current)
		if err == nil {
			d.remember(key, airport)
		}
		return airport, found, err
	}
	body, found, err := d.store.Chunk(ctx, d.manifest.DatasetID, ref)
	if err != nil {
		return nil, false, err
	}
	if !found {
		// The manifest names a chunk the store does not have. That is a broken
		// dataset rather than a missing airport, and saying so is better than
		// quietly telling a controller this field does not exist.
		return nil, false, fmt.Errorf("navdata: dataset %s is missing its %s chunk", d.manifest.DatasetID, key)
	}
	var airport Airport
	if err := DecodeChunk(ref, body, &airport); err != nil {
		return nil, false, err
	}
	d.remember(key, &airport)
	return &airport, true, nil
}

func (d *Dataset) remember(key string, airport *Airport) {
	d.mutex.Lock()
	d.airports[key] = airport
	d.mutex.Unlock()
}

// Surface answers the controller-facing port.
//
// A field the dataset has no diagram for is reported absent rather than empty,
// because a controller with no diagram must say so instead of taxiing an
// aircraft across nothing.
func (d *Dataset) Surface(ctx context.Context, airportID string) (contract.Surface, bool, error) {
	airport, found, err := d.Airport(ctx, airportID)
	if err != nil || !found {
		return contract.Surface{}, false, err
	}
	if len(airport.Surface.Nodes) == 0 {
		return contract.Surface{}, false, nil
	}
	surface := airport.Surface
	// Said at lookup rather than built into the chunk, so a dataset built
	// before the field existed answers it too.
	surface.Scenery = airport.Label
	return surface, true, nil
}

// loadIndex loads the airport index.
func (d *Dataset) loadIndex(ctx context.Context) (*airportIndex, error) {
	d.mutex.RLock()
	cached := d.index
	d.mutex.RUnlock()
	if cached != nil {
		return cached, nil
	}
	ref, described := d.manifest.Chunk(KindAirports, indexKey)
	if !described {
		return nil, fmt.Errorf("navdata: dataset %s has no airport index", d.manifest.DatasetID)
	}
	body, found, err := d.store.Chunk(ctx, d.manifest.DatasetID, ref)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("navdata: dataset %s is missing its airport index", d.manifest.DatasetID)
	}
	var index airportIndex
	if err := DecodeChunk(ref, body, &index); err != nil {
		return nil, err
	}
	index.former = map[string]string{}
	for _, airport := range index.Airports {
		for _, former := range airport.Former {
			index.former[former] = airport.ICAO
		}
	}
	d.mutex.Lock()
	d.index = &index
	d.mutex.Unlock()
	return &index, nil
}

// CurrentAirport is the identifier the dataset files an airport under: the
// one given, or the cycle's for a field the simulator's scenery still calls by
// the identifier it had before it was renamed (renames.go). Palm Beach is KDJT
// here, and an aircraft parked there reports KPBI.
func (d *Dataset) CurrentAirport(ctx context.Context, ident string) (string, error) {
	key := strings.ToUpper(strings.TrimSpace(ident))
	if key == "" {
		return key, nil
	}
	if _, described := d.manifest.Chunk(KindAirports, key); described {
		return key, nil
	}
	index, err := d.loadIndex(ctx)
	if err != nil {
		return key, err
	}
	if current, renamed := index.former[key]; renamed {
		return current, nil
	}
	return key, nil
}

// Airports lists every airport in the dataset.
func (d *Dataset) Airports(ctx context.Context) ([]AirportSummary, error) {
	index, err := d.loadIndex(ctx)
	if err != nil {
		return nil, err
	}
	return index.Airports, nil
}

// Navigation loads the sky: the controllers who own airspace, and the points,
// routes, holds and altitudes published in it.
func (d *Dataset) Navigation(ctx context.Context) (*Navigation, error) {
	d.mutex.RLock()
	cached := d.navigation
	d.mutex.RUnlock()
	if cached != nil {
		return cached, nil
	}
	ref, described := d.manifest.Chunk(KindFacilities, navigationKey)
	if !described {
		return &Navigation{}, nil
	}
	body, found, err := d.store.Chunk(ctx, d.manifest.DatasetID, ref)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("navdata: dataset %s is missing its navigation chunk", d.manifest.DatasetID)
	}
	var nav Navigation
	if err := DecodeChunk(ref, body, &nav); err != nil {
		return nil, err
	}
	indexVolumes(nav.Facilities)
	nav.indexIdents()
	d.mutex.Lock()
	d.navigation = &nav
	d.mutex.Unlock()
	return &nav, nil
}

// ControllingFacility is the controller whose airspace contains a position.
//
// The smallest volume wins, because airspace nests: a terminal area sits inside
// a centre's, and an aircraft in both is talking to the terminal controller.
func (d *Dataset) ControllingFacility(ctx context.Context, latitude, longitude, altitudeFt float64) (Facility, bool, error) {
	nav, err := d.Navigation(ctx)
	if err != nil {
		return Facility{}, false, err
	}
	best, bestArea, found := Facility{}, 0.0, false
	for _, facility := range nav.Facilities {
		if !facility.Covers(latitude, longitude, altitudeFt) {
			continue
		}
		area := facility.footprint()
		if !found || area < bestArea {
			best, bestArea, found = facility, area, true
		}
	}
	return best, found, nil
}

// CoveringFacilities is every controller whose airspace contains a position,
// smallest volume first. ControllingFacility is the first of them.
func (d *Dataset) CoveringFacilities(ctx context.Context, latitude, longitude, altitudeFt float64) ([]Facility, error) {
	nav, err := d.Navigation(ctx)
	if err != nil {
		return nil, err
	}
	var covering []Facility
	for _, facility := range nav.Facilities {
		if facility.Covers(latitude, longitude, altitudeFt) {
			covering = append(covering, facility)
		}
	}
	sort.SliceStable(covering, func(i, j int) bool {
		return covering[i].footprint() < covering[j].footprint()
	})
	return covering, nil
}

// TerminalCovers reports whether a point is inside the terminal airspace an
// airport publishes: any approach or departure volume filed under that airport.
//
// It is a different question from ControllingFacility's, and the difference
// is what a terminal controller needs: whether this airport's own volumes
// contain the point, whoever else's volume is smaller there. Toronto's Class C
// used to be filed under both Pearson and Billy Bishop, and the smallest owner
// over Pearson at 6,000 feet was Billy Bishop's; each volume now has one owner
// (TerminalFacilities), but a satellite's own shelf can still be smaller.
func (d *Dataset) TerminalCovers(ctx context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error) {
	airport = strings.ToUpper(strings.TrimSpace(airport))
	if airport == "" {
		return false, nil
	}
	nav, err := d.Navigation(ctx)
	if err != nil {
		return false, err
	}
	for _, facility := range nav.Facilities {
		if facility.Role != contract.RoleApproach && facility.Role != contract.RoleDeparture {
			continue
		}
		if !strings.EqualFold(facility.FacilityID, airport) && !strings.EqualFold(facility.ICAO, airport) {
			continue
		}
		if facility.Covers(latitude, longitude, altitudeFt) {
			return true, nil
		}
	}
	return false, nil
}

// Fix is the published point of this name nearest a position.
//
// Nearest, because an identifier does not name one place. Five-letter waypoints
// very nearly are unique and the two- and three-letter navaid idents in the
// same files are not remotely — there is a "YOW" over Ottawa and the ident
// repeats elsewhere — so the only answerable form of the question is which of
// them the aircraft asking meant.
//
// Waypoints are preferred over navaids at equal distance: a route names a
// waypoint where one exists, and a navaid on the same spot is usually the
// waypoint's own source. Only there. A waypoint of that name on the other side
// of the world is not the one meant when a navaid of that name is down the
// road. Seoul's GUKDO arrival passes "SEL", the Anyang VORTAC thirty miles
// from Incheon, and a waypoint "SEL" near Perth answered for it: Incheon
// Control told AC21 to expect descent in eight thousand four hundred miles
// (C56). Terminal fixes are included, because a departure's first point often
// is one.
func (d *Dataset) Fix(ctx context.Context, ident string, nearLatitude, nearLongitude float64) (Fix, bool, error) {
	wanted := strings.ToUpper(strings.TrimSpace(ident))
	if wanted == "" {
		return Fix{}, false, nil
	}
	nav, err := d.Navigation(ctx)
	if err != nil {
		return Fix{}, false, err
	}
	nearest := func(candidates func(consider func(Fix))) (Fix, float64, bool) {
		best, bestRange, found := Fix{}, 0.0, false
		candidates(func(candidate Fix) {
			away := roughRangeNM(nearLatitude, nearLongitude, candidate.LatitudeDeg, candidate.LongitudeDeg)
			if !found || away < bestRange {
				best, bestRange, found = candidate, away, true
			}
		})
		return best, bestRange, found
	}
	waypoint, waypointNM, isWaypoint := nearest(func(consider func(Fix)) {
		for _, i := range nav.fixesNamed[wanted] {
			consider(nav.Fixes[i])
		}
	})
	navaid, navaidNM, isNavaid := nearest(func(consider func(Fix)) {
		// Only the VORs, NDBs and DMEs a route is filed through are indexed.
		for _, i := range nav.navaidsNamed[wanted] {
			navaid := nav.Navaids[i]
			consider(Fix{
				Ident:       navaid.Ident,
				LatitudeDeg: navaid.LatitudeDeg, LongitudeDeg: navaid.LongitudeDeg,
			})
		}
	})
	switch {
	case isWaypoint && (!isNavaid || waypointNM <= navaidNM+sameSpotNM):
		return waypoint, true, nil
	case isNavaid:
		return navaid, true, nil
	}
	return Fix{}, false, nil
}

// sameSpotNM is how much nearer a navaid has to be than a waypoint of the same
// name before it is the one meant rather than the waypoint built on it.
const sameSpotNM = 1.0

// roughRangeNM is good enough to choose between two candidates that share a
// name, which is the only thing it is for. It is not a distance anybody is
// told.
func roughRangeNM(fromLat, fromLon, toLat, toLon float64) float64 {
	point := geo.At(fromLat, fromLon)
	return point.DistanceNM(geo.At(toLat, toLon))
}

// SafeAltitudes are the minimum sector altitudes this airport publishes, each
// placed at its centre.
//
// The file names a centre without placing it, so each is found by what it is:
// the airport's own reference point, the runway threshold it names, or the
// navaid of that name nearest the field. One that cannot be found is drawn
// around the airport, which is where every one of them is anyway.
func (d *Dataset) SafeAltitudes(ctx context.Context, airport *Airport) ([]contract.SafeAltitude, error) {
	if airport == nil {
		return nil, nil
	}
	published, err := d.safeAltitudesOf(ctx, strings.ToUpper(airport.ICAO))
	if err != nil {
		return nil, err
	}
	var out []contract.SafeAltitude
	for _, msa := range published {
		if len(msa.Sectors) == 0 {
			continue
		}
		latitude, longitude := airport.LatitudeDeg, airport.LongitudeDeg
		switch msa.Kind {
		case 1:
		case 10:
			if end, found := runwayEnd(airport, strings.TrimPrefix(msa.Ident, "RW")); found {
				latitude, longitude = end.LatitudeDeg, end.LongitudeDeg
			}
		default:
			fix, found, err := d.Fix(ctx, msa.Ident, airport.LatitudeDeg, airport.LongitudeDeg)
			if err != nil {
				return nil, err
			}
			if found {
				latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
			}
		}
		safe := contract.SafeAltitude{
			CentreLatitudeDeg: latitude, CentreLongitudeDeg: longitude, Magnetic: msa.Magnetic,
		}
		for _, sector := range msa.Sectors {
			safe.Sectors = append(safe.Sectors, contract.SafeSector{
				FromBearingDeg: sector.FromBearingDeg, RadiusNM: sector.RadiusNM,
				AltitudeFt: int(sector.AltitudeFt),
			})
		}
		out = append(out, safe)
	}
	return out, nil
}

func runwayEnd(airport *Airport, ident string) (contract.RunwayEnd, bool) {
	wanted := contract.NormalizeRunway(ident)
	for _, runway := range airport.Surface.Runways {
		for _, end := range runway.Ends {
			if contract.NormalizeRunway(end.Ident) == wanted {
				return end, true
			}
		}
	}
	return contract.RunwayEnd{}, false
}

func (d *Dataset) safeAltitudesOf(ctx context.Context, icao string) ([]MinimumSafeAltitude, error) {
	d.mutex.RLock()
	index := d.safe
	d.mutex.RUnlock()
	if index == nil {
		nav, err := d.Navigation(ctx)
		if err != nil {
			return nil, err
		}
		index = map[string][]MinimumSafeAltitude{}
		for _, msa := range nav.MSA {
			if msa.Airport != "" {
				index[msa.Airport] = append(index[msa.Airport], msa)
			}
		}
		d.mutex.Lock()
		d.safe = index
		d.mutex.Unlock()
	}
	return index[icao], nil
}

// OffRouteMinimum is the published minimum altitude off every route for one
// degree square, named by the whole degree of its south-west corner. It
// already clears the ground there, by the height its publisher chose, so
// nothing is added to it. found is false for a square the grid leaves out.
func (d *Dataset) OffRouteMinimum(ctx context.Context, latitudeDeg, longitudeDeg int) (feet int, found bool, err error) {
	d.mutex.RLock()
	index := d.offRoute
	d.mutex.RUnlock()
	if index == nil {
		nav, err := d.Navigation(ctx)
		if err != nil {
			return 0, false, err
		}
		index = make(map[[2]int]int, len(nav.MORA))
		for _, cell := range nav.MORA {
			index[[2]int{cell.LatitudeDeg, cell.LongitudeDeg}] = int(cell.AltitudeFt)
		}
		d.mutex.Lock()
		d.offRoute = index
		d.mutex.Unlock()
	}
	feet, found = index[[2]int{latitudeDeg, longitudeDeg}]
	return feet, found, nil
}
