package navdata

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Kind is what a source file contains. It names the meaning rather than the
// filename, because the same meaning lives at different paths depending on
// whether a cycle has been installed over the shipped data.
type Kind string

const (
	KindAirports    Kind = "airports"
	KindNavaids     Kind = "navaids"
	KindFixes       Kind = "fixes"
	KindAirways     Kind = "airways"
	KindHolds       Kind = "holds"
	KindMSA         Kind = "msa"
	KindMORA        Kind = "mora"
	KindAirportMeta Kind = "airport_meta"
	KindProcedures  Kind = "procedures"
	KindAirspace    Kind = "airspace"
	KindATC         Kind = "atc"
	KindVRP         Kind = "vrp"
	KindObstacles   Kind = "obstacles"
	KindCycle       Kind = "cycle"
	KindOceanic     Kind = "oceanic"
	KindFacilities  Kind = "facilities"
)

// Origin records where a file came from, because that decides which of two
// files describing the same airport wins.
type Origin string

const (
	// OriginCustom is data an operator installed: a purchased scenery airport,
	// or a navigation cycle laid over the shipped one. It wins.
	OriginCustom Origin = "custom"
	// OriginGlobal is what X-Plane shipped.
	OriginGlobal Origin = "global"
	// OriginBuiltIn is data no installation contains, written into the console
	// because there is nowhere else to read it from.
	OriginBuiltIn Origin = "built_in"
)

// Source is one file the dataset is built from.
type Source struct {
	Kind Kind
	// Origin decides precedence between two sources of the same kind.
	Origin Origin
	// Path is absolute, so a manifest read on another machine says plainly
	// which installation it came from.
	Path string
	// Label is how the source is named in logs and the manifest: the scenery
	// package for a custom airport file, otherwise the folder that held it.
	Label string
	Size  int64
}

// Layout is a located X-Plane installation.
type Layout struct {
	Root    string
	sources []Source
}

// looksLikeRoot is the same test v1 used from inside the simulator: an X-Plane
// folder is the one with the scenery in it.
func looksLikeRoot(dir string) bool {
	for _, marker := range []string{"Global Scenery", "Resources", "Custom Data"} {
		if info, err := os.Stat(filepath.Join(dir, marker)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// Locate resolves what an operator typed into the installation root.
//
// A path inside the installation is accepted and walked upwards, because
// "the X-Plane folder" is a thing people point at loosely and being strict
// about it buys nothing.
func Locate(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("navdata: X-Plane folder is required")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("navdata: resolve %s: %w", trimmed, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("navdata: read %s: %w", absolute, err)
	}
	if !info.IsDir() {
		absolute = filepath.Dir(absolute)
	}
	for dir := absolute; ; {
		if looksLikeRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf(
		"navdata: %s does not look like an X-Plane installation; expected a folder containing Global Scenery, Resources or Custom Data",
		absolute)
}

// Survey finds every source file the console can read under an installation.
//
// Missing files are not an error. Installations differ: not every one has a
// navigation cycle installed, obstacles, or a VRP list, and a dataset built
// from what is actually there is more useful than a refusal to build.
func Survey(root string) (*Layout, error) {
	resolved, err := Locate(root)
	if err != nil {
		return nil, err
	}
	layout := &Layout{Root: resolved}
	layout.sources = append(layout.sources, layout.airportSources()...)

	// The navigation data proper. A cycle installed into Custom Data replaces
	// the shipped file of the same name, one file at a time, so each is
	// resolved on its own rather than choosing a whole folder.
	for _, pair := range []struct {
		kind Kind
		name string
	}{
		{KindCycle, "cycle.json"},
		{KindNavaids, "earth_nav.dat"},
		{KindFixes, "earth_fix.dat"},
		{KindAirways, "earth_awy.dat"},
		{KindHolds, "earth_hold.dat"},
		{KindMSA, "earth_msa.dat"},
		{KindMORA, "earth_mora.dat"},
		{KindAirportMeta, "earth_aptmeta.dat"},
		{KindObstacles, "DOF.DAT"},
	} {
		if source, found := layout.overlaid(pair.kind, pair.name); found {
			layout.sources = append(layout.sources, source)
		}
	}
	layout.sources = append(layout.sources, layout.procedureSources()...)

	// One file each, the installed one first. X-Plane ships its own controllers
	// and airspace outside Custom Data, and a console that looked only there had
	// no centre and no terminal area anywhere without a Navigraph cycle.
	controllers := filepath.Join("1200 atc data", "Earth nav data", "atc.dat")
	for _, single := range []struct {
		kind   Kind
		custom string
		// shipped is empty for what X-Plane does not come with.
		shipped string
	}{
		{KindAirspace, filepath.Join("Custom Data", "airspaces", "airspace.txt"),
			filepath.Join("Resources", "default data", "airspaces", "airspace.txt")},
		{KindATC, filepath.Join("Custom Data", controllers),
			filepath.Join("Resources", "default scenery", controllers)},
		{KindVRP, filepath.Join("Custom Data", "vrps.csv"), ""},
		{KindAirportFrequencies, filepath.Join(navigraphDatabase...), ""},
	} {
		for _, candidate := range []struct {
			relative string
			origin   Origin
		}{{single.custom, OriginCustom}, {single.shipped, OriginGlobal}} {
			if candidate.relative == "" {
				continue
			}
			path := filepath.Join(resolved, candidate.relative)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				layout.sources = append(layout.sources, Source{
					Kind: single.kind, Origin: candidate.origin, Path: path,
					Label: filepath.Dir(candidate.relative), Size: info.Size(),
				})
				break
			}
		}
	}
	if len(layout.sources) == 0 {
		return nil, fmt.Errorf("navdata: %s contains no readable X-Plane data", resolved)
	}
	return layout, nil
}

// airportSources lists every apt.dat, custom scenery first.
//
// Order is precedence and precedence is the whole point: a scenery package that
// redraws an airport must win over the shipped one, or the console taxis
// aircraft around a field that is not the one the pilot can see. Packages are
// sorted by name so two consoles surveying one installation agree.
func (l *Layout) airportSources() []Source {
	var custom []Source
	sceneryRoot := filepath.Join(l.Root, "Custom Scenery")
	if entries, err := os.ReadDir(sceneryRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			path := filepath.Join(sceneryRoot, entry.Name(), "Earth nav data", "apt.dat")
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				continue
			}
			custom = append(custom, Source{
				Kind: KindAirports, Origin: OriginCustom, Path: path,
				Label: entry.Name(), Size: info.Size(),
			})
		}
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Label < custom[j].Label })

	global := filepath.Join(l.Root, "Global Scenery", "Global Airports", "Earth nav data", "apt.dat")
	if info, err := os.Stat(global); err == nil && !info.IsDir() {
		custom = append(custom, Source{
			Kind: KindAirports, Origin: OriginGlobal, Path: global,
			Label: "Global Airports", Size: info.Size(),
		})
	}
	return custom
}

// procedureSources lists the per-airport CIFP files, preferring an installed
// cycle over the shipped one.
func (l *Layout) procedureSources() []Source {
	seen := map[string]bool{}
	var out []Source
	for _, dir := range []struct {
		path   string
		origin Origin
	}{
		{filepath.Join(l.Root, "Custom Data", "CIFP"), OriginCustom},
		{filepath.Join(l.Root, "Resources", "default data", "CIFP"), OriginGlobal},
	} {
		entries, err := os.ReadDir(dir.path)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(strings.ToUpper(name), ".DAT") {
				continue
			}
			icao := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
			if seen[icao] {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			seen[icao] = true
			out = append(out, Source{
				Kind: KindProcedures, Origin: dir.origin,
				Path: filepath.Join(dir.path, name), Label: icao, Size: info.Size(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// overlaid resolves one navigation file, an installed cycle winning over the
// shipped data.
func (l *Layout) overlaid(kind Kind, name string) (Source, bool) {
	for _, candidate := range []struct {
		dir    string
		origin Origin
		label  string
	}{
		{filepath.Join(l.Root, "Custom Data"), OriginCustom, "Custom Data"},
		{filepath.Join(l.Root, "Resources", "default data"), OriginGlobal, "default data"},
	} {
		path := filepath.Join(candidate.dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return Source{
				Kind: kind, Origin: candidate.origin, Path: path,
				Label: candidate.label, Size: info.Size(),
			}, true
		}
	}
	return Source{}, false
}

// Sources returns every located file.
func (l *Layout) Sources() []Source { return append([]Source(nil), l.sources...) }

// Of returns the sources of one kind, in precedence order.
func (l *Layout) Of(kind Kind) []Source {
	var out []Source
	for _, source := range l.sources {
		if source.Kind == kind {
			out = append(out, source)
		}
	}
	return out
}

// First returns the winning source of a kind.
func (l *Layout) First(kind Kind) (Source, bool) {
	if matches := l.Of(kind); len(matches) > 0 {
		return matches[0], true
	}
	return Source{}, false
}
