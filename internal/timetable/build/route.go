package build

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

const (
	fixNM      = 1.5  // a procedure's fix this close to the track was flown over
	routeNM    = 1.0  // an airway point this close to the track was flown over
	terminalNM = 80.0 // a SID or STAR is matched against the track this close to its field
	fieldNM    = 5.0  // an airway point this close to either end is the field, not the route
	// minProcedureFixes is the fewest shared fixes that are flying a procedure
	// rather than crossing it.
	minProcedureFixes = 2
	gridPerDegree     = 4
)

type place struct {
	ident string
	at    geo.Point
}

// grid is places by quarter-degree cell.
type grid map[[2]int][]*place

func gridCell(degrees float64) int { return int(math.Floor(degrees * gridPerDegree)) }

func (g grid) add(p *place) {
	cell := [2]int{gridCell(p.at.LatitudeDeg), gridCell(p.at.LongitudeDeg)}
	g[cell] = append(g[cell], p)
}

// procedures is what one field publishes that a route is made of.
type procedures struct {
	ends        []navdata.Threshold
	sids, stars []procedure
}

type procedure struct {
	name     string
	branches []branch
	runways  []string // none serves every runway
}

// branch is one part of a procedure and the fixes on it: a runway's own, or one
// with no runways, which every flight on the procedure may fly.
type branch struct {
	runways []string
	fixes   []string
}

// charts is what a flight's route is read against: every fix and navaid,
// those an airway is drawn between, and each field's procedures.
type charts struct {
	fixes, onAirways grid
	files            map[string]string // CIFP file by field

	mu     sync.Mutex
	fields map[string]*procedures
}

// loadCharts reads the installation's navigation files.
func loadCharts(layout *navdata.Layout) (*charts, error) {
	read := func(kind navdata.Kind) (string, error) {
		source, found := layout.First(kind)
		if !found {
			return "", fmt.Errorf("%s has no %s file", layout.Root, kind)
		}
		text, err := os.ReadFile(source.Path)
		return string(text), err
	}
	c := &charts{fixes: grid{}, onAirways: grid{}, files: map[string]string{}, fields: map[string]*procedures{}}
	for _, source := range layout.Of(navdata.KindProcedures) {
		c.files[source.Label] = source.Path
	}
	// An airway names its points by identifier and region.
	located := map[[2]string]*place{}
	text, err := read(navdata.KindFixes)
	if err != nil {
		return nil, err
	}
	for _, fix := range navdata.ParseFixes(text) {
		p := &place{fix.Ident, geo.At(fix.LatitudeDeg, fix.LongitudeDeg)}
		c.fixes.add(p)
		if key := [2]string{fix.Ident, fix.Region}; fix.Terminal == "" || located[key] == nil {
			located[key] = p
		}
	}
	if text, err = read(navdata.KindNavaids); err != nil {
		return nil, err
	}
	for _, navaid := range navdata.ParseNavaids(text) {
		if navaid.Kind != navdata.NavaidNDB && navaid.Kind != navdata.NavaidVOR {
			continue
		}
		p := &place{navaid.Ident, geo.At(navaid.LatitudeDeg, navaid.LongitudeDeg)}
		c.fixes.add(p)
		if key := [2]string{navaid.Ident, navaid.Region}; located[key] == nil {
			located[key] = p
		}
	}
	if text, err = read(navdata.KindAirways); err != nil {
		return nil, err
	}
	drawn := map[[2]string]bool{}
	for _, airway := range navdata.ParseAirways(text) {
		for _, key := range [][2]string{{airway.From, airway.FromRegion}, {airway.To, airway.ToRegion}} {
			if p := located[key]; p != nil && !drawn[key] {
				drawn[key] = true
				c.onAirways.add(p)
			}
		}
	}
	return c, nil
}

// at is a field's procedures, read the first time they are asked for. A field
// that publishes none has none.
func (c *charts) at(icao string) *procedures {
	c.mu.Lock()
	defer c.mu.Unlock()
	if known := c.fields[icao]; known != nil {
		return known
	}
	published := &procedures{}
	if text, err := os.ReadFile(c.files[icao]); err == nil {
		published = readProcedures(string(text))
	}
	c.fields[icao] = published
	return published
}

func readProcedures(text string) *procedures {
	out := &procedures{ends: navdata.ParseThresholds(text)}
	for _, published := range navdata.ParseProcedures(text) {
		p := procedure{name: published.Ident, runways: published.Runways}
		for _, segment := range published.Segments {
			b := branch{runways: segment.Runways}
			for _, leg := range segment.Legs {
				if leg.Fix != "" {
					b.fixes = append(b.fixes, leg.Fix)
				}
			}
			p.branches = append(p.branches, b)
		}
		switch published.Kind {
		case contract.ProcedureSID:
			out.sids = append(out.sids, p)
		case contract.ProcedureSTAR:
			out.stars = append(out.stars, p)
		}
	}
	byName := func(a, b procedure) int { return strings.Compare(a.name, b.name) }
	slices.SortFunc(out.sids, byName)
	slices.SortFunc(out.stars, byName)
	return out
}

// filed is what a flight is taken to have filed.
type filed struct {
	departureRunway, arrivalRunway, sid, star, route string
}

// file derives what a flight filed from where it flew. Nothing in a recording
// says what an aircraft filed, but its track says what it flew, and the
// navdata which places along it a route is made of. The route is written as a
// planner writes one:
//
//	BOMET8 OMTOK DCT MIRUG DCT AMATU CAPTL5
//
// The SID is the origin's departure whose fixes the track passed most, serving
// the runway it left. Its exit is the last fix passed of those a flight off that
// runway flies, and one that passed none of them did not fly it. The STAR is the
// same at the destination, with the first of them as its entry. Between are
// the airway points the track passed, in order, and only those: it also passes
// VFR call-up points and approach waypoints, and no route is filed through
// them.
func (c *charts) file(f flown) filed {
	first, last := &f.samples[0], &f.samples[len(f.samples)-1]
	from, to := geo.At(first.lat, first.lon), geo.At(last.lat, last.lon)
	origin, destination := c.at(f.origin.icao), c.at(f.destination.icao)
	out := filed{departureRunway: runwayUsed(first, origin.ends), arrivalRunway: runwayUsed(last, destination.ends)}

	var enroute []passing
	for _, p := range passed(f.samples, c.onAirways, routeNM) {
		if from.DistanceNM(p.at) > fieldNM && to.DistanceNM(p.at) > fieldNM {
			enroute = append(enroute, p)
		}
	}
	// Every fix is looked for near each field, where a procedure is flown. A
	// transition can begin further out, so airway points count towards one too.
	flownBy := func(book []procedure, field geo.Point) []passing {
		if len(book) == 0 {
			return nil
		}
		var terminal []sample
		for _, s := range f.samples {
			if at := geo.At(s.lat, s.lon); at.DistanceNM(field) <= terminalNM {
				terminal = append(terminal, s)
			}
		}
		return append(passed(terminal, c.fixes, fixNM), enroute...)
	}
	start, end := math.Inf(-1), math.Inf(1)
	var exit, entry string
	outbound, inbound := flownBy(origin.sids, from), flownBy(destination.stars, to)
	if sid := bestProcedure(outbound, origin.sids, out.departureRunway); sid != nil {
		own := sid.fixes(out.departureRunway)
		for _, p := range outbound {
			if own[p.ident] && p.when >= start {
				start, exit = p.when, p.ident
			}
		}
		if exit != "" {
			out.sid = sid.name
		}
	}
	if star := bestProcedure(inbound, destination.stars, out.arrivalRunway); star != nil {
		own := star.fixes(out.arrivalRunway)
		for _, p := range inbound {
			if own[p.ident] && p.when < end {
				end, entry = p.when, p.ident
			}
		}
		if entry != "" {
			out.star = star.name
		}
	}
	// On a short hop the two overlap: both are kept, with nothing between.
	var hops []string
	hop := func(ident string) {
		if ident != "" && (len(hops) == 0 || hops[len(hops)-1] != ident) {
			hops = append(hops, ident)
		}
	}
	hop(exit)
	for _, p := range enroute {
		if start < p.when && p.when < end {
			hop(p.ident)
		}
	}
	hop(entry)
	out.route = strings.Join(strings.Fields(out.sid+" "+strings.Join(hops, " DCT ")+" "+out.star), " ")
	return out
}

// runwayUsed is the end an aircraft is using: the nearest threshold within 30
// degrees of its track, because a departure lifts off near the far end, or
// the nearest of all where none is.
func runwayUsed(s *sample, ends []navdata.Threshold) string {
	at := geo.At(s.lat, s.lon)
	best, nearest, aligned := "", math.Inf(1), false
	for _, end := range ends {
		number, err := strconv.Atoi(strings.TrimRight(end.Ident, "LCR"))
		along := err == nil && s.trackDeg.ok && turn(s.trackDeg.v, float64(number)*10) <= 30
		if aligned && !along {
			continue
		}
		nm := at.DistanceNM(geo.At(end.LatitudeDeg, end.LongitudeDeg))
		if along && !aligned || nm < nearest {
			best, nearest, aligned = end.Ident, nm, along
		}
	}
	return best
}

// bestProcedure is the one sharing the most fixes with those flown.
func bestProcedure(flown []passing, book []procedure, runway string) *procedure {
	names := map[string]bool{}
	for _, p := range flown {
		names[p.ident] = true
	}
	var best *procedure
	most := minProcedureFixes - 1
	for i := range book {
		p := &book[i]
		if !p.serves(runway) {
			continue
		}
		shared := 0
		for fix := range p.fixes("") {
			if names[fix] {
				shared++
			}
		}
		if shared > most {
			best, most = p, shared
		}
	}
	return best
}

// serves is whether a procedure is flown from or to a runway. One published
// for all of a set of parallels (ARINC's RW20B) is read as its left and its
// right, and serves the one between them too.
func (p *procedure) serves(runway string) bool { return servedBy(p.runways, runway) }

func servedBy(runways []string, runway string) bool {
	if len(runways) == 0 || runway == "" || slices.Contains(runways, runway) {
		return true
	}
	number := strings.TrimRight(runway, "LCR")
	return slices.Contains(runways, number) || runway == number+"C" &&
		slices.Contains(runways, number+"L") && slices.Contains(runways, number+"R")
}

// fixes is what a flight using that runway passes on the procedure. Another
// runway's branch is not among them: a flight turned on course off its own can
// pass over a fix of another by chance.
func (p *procedure) fixes(runway string) map[string]bool {
	own := map[string]bool{}
	for _, b := range p.branches {
		if servedBy(b.runways, runway) {
			for _, fix := range b.fixes {
				own[fix] = true
			}
		}
	}
	return own
}

// passing is a place a track passed, and when it was closest.
type passing struct {
	*place
	when float64
}

// passed is every place within nm of a track, in the order passed. One passed
// twice counts once, where the track came closest.
func passed(samples []sample, places grid, nm float64) []passing {
	type closest struct{ nm, when float64 }
	best := map[*place]closest{}
	for i := 1; i < len(samples); i++ {
		a, b := &samples[i-1], &samples[i]
		dlat := nm / 60
		dlon := nm / (60 * max(0.05, math.Cos(max(math.Abs(a.lat), math.Abs(b.lat))*math.Pi/180)))
		if math.Abs(a.lon-b.lon) > 180 {
			continue // across the date line the flat arithmetic below is wrong
		}
		for row := gridCell(min(a.lat, b.lat) - dlat); row <= gridCell(max(a.lat, b.lat)+dlat); row++ {
			for column := gridCell(min(a.lon, b.lon) - dlon); column <= gridCell(max(a.lon, b.lon)+dlon); column++ {
				for _, p := range places[[2]int{row, column}] {
					off, along := fromSegment(p.at, a, b)
					if off > nm {
						continue
					}
					if known, found := best[p]; !found || off < known.nm {
						best[p] = closest{off, a.at + along*(b.at-a.at)}
					}
				}
			}
		}
	}
	out := make([]passing, 0, len(best))
	for p, c := range best {
		out = append(out, passing{p, c.when})
	}
	slices.SortFunc(out, func(a, b passing) int {
		switch {
		case a.when < b.when:
			return -1
		case a.when > b.when:
			return 1
		}
		return strings.Compare(a.ident, b.ident)
	})
	return out
}

// fromSegment is how far p is from the line between two samples, NM, and how
// far along it the closest point is, 0 to 1. The earth is flat around p.
func fromSegment(p geo.Point, a, b *sample) (nm, along float64) {
	k := math.Cos(p.LatitudeDeg * math.Pi / 180)
	ax, ay := (a.lon-p.LongitudeDeg)*60*k, (a.lat-p.LatitudeDeg)*60
	dx, dy := (b.lon-a.lon)*60*k, (b.lat-a.lat)*60
	if span := dx*dx + dy*dy; span > 0 {
		along = max(0, min(1, -(ax*dx+ay*dy)/span))
	}
	return math.Hypot(ax+along*dx, ay+along*dy), along
}
