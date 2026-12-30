package navdata

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// airportIndex is the small chunk every console loads: enough to find an
// airport and know what it is, without pulling its taxi graph.
type airportIndex struct {
	Airports []AirportSummary `json:"airports"`
	// former is each renamed field's current identifier by its old one,
	// worked out when the index is loaded.
	former map[string]string
}

// AirportSummary is one airport as the index knows it.
type AirportSummary struct {
	ICAO string `json:"icao"`
	// Former are the identifiers the field had before the cycle renamed it.
	Former []string `json:"former,omitempty"`
	Name   string   `json:"name,omitempty"`
	// Country is the field's ISO 3166-1 alpha-3 code, the state its positions
	// work to the order of.
	Country      string      `json:"country,omitempty"`
	LatitudeDeg  float64     `json:"latitude_deg"`
	LongitudeDeg float64     `json:"longitude_deg"`
	ElevationFt  float64     `json:"elevation_ft"`
	Origin       Origin      `json:"origin"`
	Label        string      `json:"label"`
	Frequencies  []Frequency `json:"frequencies,omitempty"`
	// HasSurface says whether an airport chunk carries a taxi graph. Most of
	// the world's 38,000 airports are grass strips without one.
	HasSurface bool `json:"has_surface"`
}

const (
	indexKey      = "index"
	navigationKey = "navigation"
)

// Navigation is everything that is not an airport: fixes, airways and the
// controllers who own the sky. It is one chunk because its readers load it
// whole.
type Navigation struct {
	Facilities []Facility            `json:"facilities,omitempty"`
	Fixes      []Fix                 `json:"fixes,omitempty"`
	Navaids    []Navaid              `json:"navaids,omitempty"`
	Airways    []Airway              `json:"airways,omitempty"`
	Holds      []Hold                `json:"holds,omitempty"`
	MSA        []MinimumSafeAltitude `json:"msa,omitempty"`
	MORA       []MORACell            `json:"mora,omitempty"`
	Meta       []AirportMeta         `json:"airport_meta,omitempty"`
	// Declination is the export's magnetic variation grid, where there is
	// one: 360 columns of longitude from 0°E, each 181 latitudes from 90°S.
	Declination []float32 `json:"declination,omitempty"`

	// fixesNamed and navaidsNamed are Fixes and Navaids by upper-case ident, in
	// file order, built once when the chunk is loaded. Fix is asked thousands
	// of times a second when the sky is busy, too often to scan the world's
	// quarter of a million fixes each time.
	fixesNamed   map[string][]int
	navaidsNamed map[string][]int
}

// indexIdents fills the ident indexes Fix reads. Only the navaids a route is
// filed through are indexed: a localiser or a glideslope carries its own ident
// and is not a point anybody flies to.
func (nav *Navigation) indexIdents() {
	nav.fixesNamed = make(map[string][]int, len(nav.Fixes))
	for i, fix := range nav.Fixes {
		ident := strings.ToUpper(fix.Ident)
		nav.fixesNamed[ident] = append(nav.fixesNamed[ident], i)
	}
	nav.navaidsNamed = make(map[string][]int)
	for i, navaid := range nav.Navaids {
		switch navaid.Kind {
		case NavaidVOR, NavaidNDB, NavaidDMEStandalone:
			ident := strings.ToUpper(navaid.Ident)
			nav.navaidsNamed[ident] = append(nav.navaidsNamed[ident], i)
		}
	}
}

// Builder turns an X-Plane installation into a stored dataset.
type Builder struct {
	store Store
	owner string
	log   *slog.Logger
}

func NewBuilder(store Store, owner string, log *slog.Logger) (*Builder, error) {
	if store == nil {
		return nil, fmt.Errorf("navdata: dataset store is required")
	}
	if strings.TrimSpace(owner) == "" {
		return nil, fmt.Errorf("navdata: builder owner is required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Builder{store: store, owner: owner, log: log}, nil
}

// Result says what a build did.
type Result struct {
	Manifest Manifest
	// Built is false when the dataset already existed, the common case: an
	// installation that has not changed produces the same dataset ID.
	Built bool
	// Activated is false when another console had already made this the active
	// dataset.
	Activated bool
}

// Ensure makes the dataset for an installation available and active.
//
// The identity is computed before anything is parsed, so of two consoles
// pointed at one installation the second finds the work done rather than
// repeating it.
func (b *Builder) Ensure(ctx context.Context, root string) (Result, error) {
	layout, err := Survey(root)
	if err != nil {
		return Result{}, err
	}
	cycle := ReadCycle(layout.Root)
	sources, err := Fingerprints(layout.Sources())
	if err != nil {
		return Result{}, err
	}
	// The oceanic table is part of the dataset even though no file holds it, so
	// editing it produces a different dataset like any other source change.
	sources = append(sources, oceanicFingerprint())
	datasetID := DatasetID(cycle, sources)

	if manifest, found, err := b.store.Manifest(ctx, datasetID); err != nil {
		return Result{}, err
	} else if found {
		if err := manifest.Validate(); err == nil {
			activated, err := b.activate(ctx, datasetID)
			return Result{Manifest: manifest, Activated: activated}, err
		}
		// A stored manifest that fails its own validation is from a build that
		// did not finish, or from a console with another schema, so it is
		// rebuilt.
		b.log.Warn("stored dataset failed validation, rebuilding", "dataset_id", datasetID)
	}

	held, err := b.store.Lease(ctx, datasetID, b.owner)
	if err != nil {
		return Result{}, err
	}
	if !held {
		// Another console is building this exact dataset, so wait for it.
		return b.await(ctx, datasetID)
	}
	defer func() { _ = b.store.Release(ctx, datasetID, b.owner) }()

	b.log.Info("building navdata dataset",
		"dataset_id", datasetID, "root", layout.Root, "cycle", cycle.Describe(),
		"sources", len(sources))
	started := time.Now()
	manifest, err := b.build(ctx, layout, cycle, sources, datasetID)
	if err != nil {
		return Result{}, err
	}
	manifest.BuildDuration = time.Since(started)

	// The manifest is stored only after every chunk it names is already
	// stored, so a manifest a reader can see is a dataset a reader can load.
	if err := b.store.PutManifest(ctx, manifest); err != nil {
		return Result{}, err
	}
	activated, err := b.activate(ctx, datasetID)
	if err != nil {
		return Result{}, err
	}
	b.log.Info("navdata dataset built",
		"dataset_id", datasetID, "duration", manifest.BuildDuration.Round(time.Millisecond),
		"chunks", len(manifest.Chunks), "counts", manifest.Counts)
	return Result{Manifest: manifest, Built: true, Activated: activated}, nil
}

// build parses an installation into chunks, stored as it goes, and returns
// the manifest naming them.
//
// The order matters: a field the cycle renamed has to have its new identifier
// before anything from the cycle is attached to it, and the sky is worked out
// from the finished airports.
func (b *Builder) build(ctx context.Context, layout *Layout, cycle Cycle, sources []Fingerprint, datasetID string) (Manifest, error) {
	manifest := Manifest{
		DatasetID: datasetID, Root: layout.Root, Cycle: cycle,
		ParserVersion: ParserVersion, SchemaVersion: SchemaVersion,
		BuiltAt: time.Now().UTC(), Sources: sources, Counts: map[string]int{},
	}

	airports, err := b.parseAirports(layout)
	if err != nil {
		return Manifest{}, err
	}
	b.renameAirports(ctx, layout, airports, &manifest)
	renumbered := b.renumberRunways(ctx, layout, airports, &manifest)
	b.supplementFrequencies(ctx, layout, airports, &manifest)
	manifest.Counts["faa_ground_corrected"] = CorrectGround(airports)
	b.log.Info("ground frequencies corrected from the FAA's", "fields", manifest.Counts["faa_ground_corrected"])
	b.nameFrequencies(ctx, layout, airports)
	exported := b.attachExportedProcedures(ctx, layout, airports, &manifest)
	b.attachLocalizers(ctx, layout, airports, &manifest)
	if err := b.attachCIFPProcedures(ctx, layout, airports, exported, !renumbered, &manifest); err != nil {
		return Manifest{}, err
	}
	if text, found := b.readFirst(layout, KindNavaids); found {
		located, missing := locateLegEnds(airports, ParseNavaids(text))
		b.log.Info("procedure legs ending at a navaid", "located", located, "navaid_unknown", missing)
		manifest.Counts["legs_to_a_navaid"] = located
	}

	if err := b.storeAirports(ctx, airports, &manifest); err != nil {
		return Manifest{}, err
	}
	if err := b.buildNavigation(ctx, layout, airports, &manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// parseAirports reads every apt.dat of the installation, custom before
// global.
func (b *Builder) parseAirports(layout *Layout) (map[string]*Airport, error) {
	airports := map[string]*Airport{}
	for _, source := range layout.Of(KindAirports) {
		body, err := os.ReadFile(source.Path)
		if err != nil {
			return nil, fmt.Errorf("navdata: read %s: %w", source.Path, err)
		}
		added := ParseAirports(string(body), source, airports)
		b.log.Debug("parsed airport source",
			"label", source.Label, "origin", source.Origin, "airports", added)
	}
	if len(airports) == 0 {
		return nil, fmt.Errorf("navdata: %s produced no airports", layout.Root)
	}
	return airports, nil
}

// renameAirports gives a field the cycle renamed the cycle's identifier. It
// runs before anything from the cycle is attached, so the field's frequencies,
// procedures, localizers and TRACON all find it.
func (b *Builder) renameAirports(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return
	}
	published, err := ReadNavigraphAirports(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph airports not read, renamed fields keep their scenery identifier",
			"path", source.Path, "error", err)
		return
	}
	renames := RenamedAirports(published, airports)
	RenameAirports(airports, renames)
	manifest.Counts["renamed_airports"] = len(renames)
	for former, current := range renames {
		b.log.Info("airport renamed by the cycle", "scenery", former, "cycle", current)
	}
}

// renumberRunways gives every runway the cycle has renumbered the cycle's
// number, before its procedures and localizers are attached by it, and reports
// whether the export could say. Without one the CIFP files do.
func (b *Builder) renumberRunways(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) bool {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return false
	}
	published, err := ReadNavigraphRunways(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph runways not read, using CIFP", "path", source.Path, "error", err)
		return false
	}
	count, fields := 0, 0
	for ident, runways := range published {
		airport := airports[ident]
		if airport == nil {
			continue
		}
		if renumbered := RenumberRunways(airport, runways); renumbered > 0 {
			count += renumbered
			fields++
		}
	}
	b.log.Info("runways renumbered by the cycle", "runways", count, "airports", fields)
	manifest.Counts["renumbered_runways"] = count
	return true
}

// supplementFrequencies adds the services the export publishes at a field and
// apt.dat does not.
func (b *Builder) supplementFrequencies(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return
	}
	added, err := SupplementFrequencies(ctx, source.Path, airports)
	if err != nil {
		// A broken export costs only the frequencies it would have added;
		// apt.dat's own are still there.
		b.log.Warn("navigraph airport frequencies not read", "path", source.Path, "error", err)
		return
	}
	b.log.Info("navigraph airport frequencies added", "path", source.Path, "frequencies", added)
	manifest.Counts["navigraph_frequencies"] = added
}

// nameFrequencies gives every controller frequency its name on the radio,
// from Navigraph's call names where the installation has them (spoken.go).
func (b *Builder) nameFrequencies(ctx context.Context, layout *Layout, airports map[string]*Airport) {
	var calls CallNames
	if source, found := layout.First(KindAirportFrequencies); found {
		read, err := ReadCallNames(ctx, source.Path)
		if err != nil {
			b.log.Warn("navigraph call names not read", "path", source.Path, "error", err)
		} else {
			calls = read
		}
	}
	NameFrequencies(airports, calls)
}

// attachExportedProcedures gives each field the procedures the Navigraph
// export publishes for it, and returns them by airport, so the CIFP files
// after it fill in only the fields the export leaves out.
func (b *Builder) attachExportedProcedures(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) map[string][]contract.Procedure {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return nil
	}
	exported, err := ReadNavigraphProcedures(ctx, source.Path)
	if err != nil {
		// The CIFP files are the same procedures from an older cycle.
		b.log.Warn("navigraph procedures not read, using CIFP", "path", source.Path, "error", err)
		return nil
	}
	count := 0
	for ident, list := range exported {
		if airport, known := airports[ident]; known {
			airport.Procedures = list
			count += len(list)
		}
	}
	manifest.Counts["navigraph_procedures"] = count
	return exported
}

// attachLocalizers gives each field the localizers the Navigraph export
// publishes for it.
func (b *Builder) attachLocalizers(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return
	}
	localizers, err := ReadNavigraphLocalizers(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph localizers not read", "path", source.Path, "error", err)
		return
	}
	count := 0
	for ident, list := range localizers {
		if airport, known := airports[ident]; known {
			airport.Localizers = list
			count += len(list)
		}
	}
	manifest.Counts["localizers"] = count
}

// attachCIFPProcedures reads the per-airport CIFP files of the fields the
// export did not cover, and counts every procedure attached either way. Of a
// field it did cover, the file says whether the courses are true.
// renumber gives the runways the files' numbers too, where no export has.
func (b *Builder) attachCIFPProcedures(ctx context.Context, layout *Layout, airports map[string]*Airport, exported map[string][]contract.Procedure, renumber bool, manifest *Manifest) error {
	procedures := manifest.Counts["navigraph_procedures"]
	for _, source := range layout.Of(KindProcedures) {
		airport, known := airports[strings.ToUpper(source.Label)]
		if !known {
			// A procedure file for a field this installation's apt.dat does not
			// describe has nothing to attach to. A renamed field's file under its
			// old identifier, from the cycle before the rename, is one.
			continue
		}
		body, err := os.ReadFile(source.Path)
		if err != nil {
			return fmt.Errorf("navdata: read %s: %w", source.Path, err)
		}
		if _, covered := exported[strings.ToUpper(source.Label)]; covered {
			// The export has this field's procedures, from the same data.
			if cifp.PublishesTrue(string(body)) {
				readCoursesTrue(airport.Procedures)
				manifest.Counts["courses_published_true"]++
			}
			continue
		}
		airport.Procedures = ParseProcedures(string(body))
		if renumber {
			manifest.Counts["renumbered_runways"] += RenumberRunways(airport, ParseRunways(string(body)))
		}
		procedures += len(airport.Procedures)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	b.log.Debug("parsed instrument procedures",
		"files", len(layout.Of(KindProcedures)), "procedures", procedures)
	manifest.Counts["procedures"] = procedures
	return nil
}

// storeAirports stores one chunk per airport, then the index of them all.
func (b *Builder) storeAirports(ctx context.Context, airports map[string]*Airport, manifest *Manifest) error {
	icaos := make([]string, 0, len(airports))
	for icao := range airports {
		icaos = append(icaos, icao)
	}
	sort.Strings(icaos)

	index := airportIndex{Airports: make([]AirportSummary, 0, len(icaos))}
	for _, icao := range icaos {
		airport := airports[icao]
		if err := b.storeChunk(ctx, manifest, KindAirports, icao, airport); err != nil {
			return err
		}
		index.Airports = append(index.Airports, AirportSummary{
			ICAO: airport.ICAO, Former: airport.Former, Name: airport.Name, Country: contract.CountryCode(airport.Country),
			LatitudeDeg: airport.LatitudeDeg, LongitudeDeg: airport.LongitudeDeg,
			ElevationFt: airport.ElevationFt, Origin: airport.Origin, Label: airport.Label,
			Frequencies: airport.Frequencies, HasSurface: len(airport.Surface.Nodes) > 0,
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if err := b.storeChunk(ctx, manifest, KindAirports, indexKey, index); err != nil {
		return err
	}

	manifest.Counts["airports"] = len(icaos)
	manifest.Counts["surfaces"] = countSurfaces(airports)
	manifest.Counts["with_procedures"] = countWithProcedures(airports)
	manifest.Counts["controlled"] = countControlled(airports)
	return nil
}

// storeChunk encodes and stores one chunk and names it in the manifest.
func (b *Builder) storeChunk(ctx context.Context, manifest *Manifest, kind Kind, key string, value any) error {
	body, ref, err := EncodeChunk(kind, key, value)
	if err != nil {
		return err
	}
	if err := b.store.PutChunk(ctx, manifest.DatasetID, ref, body); err != nil {
		return err
	}
	manifest.Chunks = append(manifest.Chunks, ref)
	return nil
}

// buildNavigation parses everything that is not an airport.
//
// A source the installation does not have is skipped rather than failing the
// build: installations differ, and a dataset with no obstacle file is still a
// dataset a controller can work from.
func (b *Builder) buildNavigation(ctx context.Context, layout *Layout, airports map[string]*Airport, manifest *Manifest) error {
	var nav Navigation
	nav.Facilities = append(nav.Facilities, oceanicFacilities()...)
	nav.Facilities = append(nav.Facilities, b.publishedFacilities(layout, airports)...)
	terminal, published := b.terminalFacilities(layout, airports, manifest)
	nav.Facilities = append(nav.Facilities, terminal...)
	// A tower keeps its zone; what atc.dat filed above it is the field's
	// terminal position's or nobody's.
	before := len(nav.Facilities)
	nav.Facilities = SplitTowers(nav.Facilities, airports, published)
	manifest.Counts["tower_sky_reassigned"] = len(nav.Facilities) - before
	nav.Facilities = b.outlineRegions(ctx, layout, nav.Facilities, manifest)
	// Which of a facility's channels is its own is decided from the names the
	// airports inside it published, so this needs every facility and every
	// airport.
	ClaimChannels(nav.Facilities, airports)
	b.placeSectors(ctx, layout, nav.Facilities, airports, manifest)
	// The state each one belongs to comes from the same airports, and decides
	// whose air traffic order its controller works to.
	PlaceFacilities(nav.Facilities, airports)

	b.readNavigationFiles(layout, &nav)
	nav.Declination = b.readDeclination(ctx, layout, manifest)

	if err := b.storeChunk(ctx, manifest, KindFacilities, navigationKey, nav); err != nil {
		return err
	}
	manifest.Counts["facilities"] = len(nav.Facilities)
	manifest.Counts["fixes"] = len(nav.Fixes)
	manifest.Counts["navaids"] = len(nav.Navaids)
	manifest.Counts["airways"] = len(nav.Airways)
	manifest.Counts["holds"] = len(nav.Holds)
	manifest.Counts["msa"] = len(nav.MSA)
	manifest.Counts["mora"] = len(nav.MORA)
	return nil
}

// readFirst is the text of the installation's first source of a kind, and
// false where it has none or it cannot be read.
func (b *Builder) readFirst(layout *Layout, kind Kind) (string, bool) {
	source, found := layout.First(kind)
	if !found {
		return "", false
	}
	body, err := os.ReadFile(source.Path)
	if err != nil {
		b.log.Warn("navdata source could not be read",
			"kind", kind, "path", source.Path, "error", err)
		return "", false
	}
	return string(body), true
}

// publishedFacilities is the controllers atc.dat draws, with each TRACON cut
// back to its terminal area by BoundTerminals.
func (b *Builder) publishedFacilities(layout *Layout, airports map[string]*Airport) []Facility {
	text, found := b.readFirst(layout, KindATC)
	if !found {
		return nil
	}
	return BoundTerminals(ParseFacilities(text), airports)
}

// terminalFacilities is the terminal areas, which atc.dat draws for no
// Canadian field, and the published airspace they were worked out from. The
// file supplies the boundary only; the position that works it is the one the
// field already publishes.
func (b *Builder) terminalFacilities(layout *Layout, airports map[string]*Airport, manifest *Manifest) ([]Facility, []ControlledAirspace) {
	text, found := b.readFirst(layout, KindAirspace)
	if !found {
		return nil, nil
	}
	published := ParseControlledAirspace(text)
	terminal := TerminalFacilities(airports, published)
	manifest.Counts["airspace_volumes"] = len(published)
	manifest.Counts["terminal_areas"] = len(terminal)
	b.log.Debug("parsed published airspace",
		"volumes", len(published), "terminal_positions", len(terminal))
	return terminal, published
}

// outlineRegions applies the published region outlines: the oceanic areas on
// their own lines rather than rectangles, and a centre for every region that
// has a frequency and no centre in atc.dat.
func (b *Builder) outlineRegions(ctx context.Context, layout *Layout, facilities []Facility, manifest *Manifest) []Facility {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return facilities
	}
	regions, err := ReadNavigraphRegions(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph regions not read", "path", source.Path, "error", err)
		return facilities
	}
	facilities, outlined, added := applyRegions(facilities, regions)
	manifest.Counts["oceanic_outlined"] = outlined
	manifest.Counts["regions_added"] = added
	return facilities
}

// placeSectors gives each centre its sectors, from the centre frequency its
// fields list as the one to call near them (sector.go).
func (b *Builder) placeSectors(ctx context.Context, layout *Layout, facilities []Facility, airports map[string]*Airport, manifest *Manifest) {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return
	}
	centres, err := ReadCentreChannels(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph centre frequencies not read, every centre is one position",
			"path", source.Path, "error", err)
		return
	}
	manifest.Counts["centre_sector_fields"] = PlaceSectors(facilities, airports, centres)
}

// readNavigationFiles reads the waypoints, navaids, airways, holdings and
// safe altitudes.
//
// They come from the X-Plane files even where Navigraph is installed. The files
// are its own export of the same cycle and the more complete copy: the Little
// Navmap database drops the airport every terminal waypoint belongs to and
// about 6,200 enroute holds (docs/navigraph.md).
func (b *Builder) readNavigationFiles(layout *Layout, nav *Navigation) {
	if text, found := b.readFirst(layout, KindFixes); found {
		nav.Fixes = ParseFixes(text)
	}
	if text, found := b.readFirst(layout, KindNavaids); found {
		nav.Navaids = ParseNavaids(text)
	}
	if text, found := b.readFirst(layout, KindAirways); found {
		nav.Airways = ParseAirways(text)
	}
	if text, found := b.readFirst(layout, KindHolds); found {
		nav.Holds = ParseHolds(text)
	}
	if text, found := b.readFirst(layout, KindMSA); found {
		nav.MSA = ParseMSA(text)
	}
	if text, found := b.readFirst(layout, KindMORA); found {
		nav.MORA = ParseMORA(text)
	}
	if text, found := b.readFirst(layout, KindAirportMeta); found {
		nav.Meta = ParseAirportMeta(text)
	}
}

// readDeclination is the export's magnetic variation grid, or nil. Without it
// a heading comes from the runways' painted numbers.
func (b *Builder) readDeclination(ctx context.Context, layout *Layout, manifest *Manifest) []float32 {
	source, found := layout.First(KindAirportFrequencies)
	if !found {
		return nil
	}
	grid, err := ReadNavigraphDeclination(ctx, source.Path)
	if err != nil {
		b.log.Warn("navigraph declination not read", "path", source.Path, "error", err)
		return nil
	}
	manifest.Counts["declination"] = len(grid)
	return grid
}

func countSurfaces(airports map[string]*Airport) int {
	total := 0
	for _, airport := range airports {
		if len(airport.Surface.Nodes) > 0 {
			total++
		}
	}
	return total
}

func countWithProcedures(airports map[string]*Airport) int {
	count := 0
	for _, airport := range airports {
		if len(airport.Procedures) > 0 {
			count++
		}
	}
	return count
}

func countControlled(airports map[string]*Airport) int {
	total := 0
	for _, airport := range airports {
		for _, frequency := range airport.Frequencies {
			if frequency.Service.Controlled() {
				total++
				break
			}
		}
	}
	return total
}

func (b *Builder) activate(ctx context.Context, datasetID string) (bool, error) {
	active, found, err := b.store.Active(ctx)
	if err != nil {
		return false, err
	}
	if found && active == datasetID {
		// Already active, and activated again so the store keeps it: a dataset
		// is written with an expiry, and the one in use must not have one.
		if _, err := b.store.Activate(ctx, datasetID); err != nil {
			return false, err
		}
		return false, nil
	}
	previous, err := b.store.Activate(ctx, datasetID)
	if err != nil {
		return false, err
	}
	// The dataset it replaced is left in place for the store's rollback window,
	// after which it expires, so an operator who activated a bad cycle can go
	// back.
	if previous != "" {
		b.log.Info("navdata dataset activated",
			"dataset_id", datasetID, "previous", previous)
	}
	return true, nil
}

// await waits for whichever console holds the lease to finish.
func (b *Builder) await(ctx context.Context, datasetID string) (Result, error) {
	b.log.Info("another console is building this dataset", "dataset_id", datasetID)
	for range 600 {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(time.Second):
		}
		manifest, found, err := b.store.Manifest(ctx, datasetID)
		if err != nil {
			return Result{}, err
		}
		if found && manifest.Validate() == nil {
			activated, err := b.activate(ctx, datasetID)
			return Result{Manifest: manifest, Activated: activated}, err
		}
	}
	return Result{}, fmt.Errorf("navdata: timed out waiting for dataset %s to be built", datasetID)
}
