package routing

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// Which part of a field each of its Ground positions works
// (docs/architecture/traffic-flow.md, "Ground by area").
//
// A field that publishes several Ground frequencies gives each an area. Three
// things say what it is, and the first that answers is believed:
//
//  1. The preferences table (runwayinuse.Ground): a side of the field or the
//     runways each position serves, typed from a chart or generated from the
//     FAA's frequency file.
//  2. The names the field publishes them under, where each carries a compass
//     word or its runways: "Ground South", "GND (18R/36L)".
//  3. Nothing published: strips along the main runways, one per position, cut
//     so each holds as many stands as the next. Along and not across, because
//     aircraft taxi along the runways and a line across them is crossed by
//     nearly every one. Every two-way split the FAA publishes runs along.
//
// No model reads any of it. A field where a name is an apron or a metering
// position is divided by what its positions do and not by area, and one the
// table marks as not divided has spares: both are left to the names and the
// load, as before this existed.
//
// The areas are of every published position. With fewer open, an aircraft
// whose own position is closed goes to the open one whose area is nearest.

// groundKind is what a field's areas are made of. A field has one kind: a
// side and a distance to a runway cannot be compared.
type groundKind int

const (
	groundSides groundKind = iota
	groundRunways
	groundStrips
)

// groundMiddleMeters is how far from the middle of the field a position
// published as its centre reaches, against positions published as sides, at a
// field with no stands to size it by.
const groundMiddleMeters = 600

// groundTieMeters is how close two positions' claims on a place are before
// they count as equal, and the quieter channel takes the aircraft.
const groundTieMeters = 1

// groundArea is one position's part of the field.
type groundArea struct {
	hz contract.FrequencyHz
	// centre, or the bearing of the side from the middle.
	centre     bool
	bearingDeg float64
	// runways are the pavements the position serves, end to end.
	runways [][2]geo.Point
	// from and to bound a strip, in metres across the divider.
	from, to float64
}

// groundField is a field's areas.
type groundField struct {
	kind   groundKind
	middle geo.Point
	// dividerDeg is the bearing the strips run along.
	dividerDeg float64
	// middleMeters is how far a position published as the centre reaches.
	middleMeters float64
	areas        []groundArea
}

// claim is how strongly an area holds a place, in metres: the larger, the more
// it is this position's.
func (f *groundField) claim(area *groundArea, at geo.Point) float64 {
	switch f.kind {
	case groundSides:
		if area.centre {
			return f.middleMeters
		}
		east, north := f.middle.OffsetMeters(at)
		bearing := area.bearingDeg * math.Pi / 180
		return east*math.Sin(bearing) + north*math.Cos(bearing)
	case groundRunways:
		nearest := math.Inf(1)
		for _, runway := range area.runways {
			nearest = math.Min(nearest, at.MetersFromSegment(runway[0], runway[1]))
		}
		return -nearest
	default:
		across := f.across(at)
		switch {
		case across < area.from:
			return across - area.from
		case across > area.to:
			return area.to - across
		}
		return 0
	}
}

// across is how far a place lies to the right of the divider through the
// middle, in metres.
func (f *groundField) across(at geo.Point) float64 {
	east, north := f.middle.OffsetMeters(at)
	bearing := f.dividerDeg * math.Pi / 180
	return east*math.Cos(bearing) - north*math.Sin(bearing)
}

// byArea is the open Ground position whose area the aircraft is in. It answers
// nothing for a field with no areas, and for an aircraft that cannot be placed
// on it.
func (d *Directory) byArea(ctx context.Context, facility string, airport navdata.Airport,
	published, open []contract.StationView, at contract.AircraftState) (contract.StationView, bool) {
	position, reference := at.Position(), geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	if !position.Usable() || !reference.Usable() ||
		metersPerNauticalMile*reference.DistanceNM(position) > sectorRangeMeters {
		return contract.StationView{}, false
	}
	field := d.groundField(facility, airport, published)
	if field == nil {
		return contract.StationView{}, false
	}
	var best []contract.StationView
	strongest := math.Inf(-1)
	for _, station := range open {
		for i := range field.areas {
			if field.areas[i].hz != station.FrequencyHz {
				continue
			}
			claim := field.claim(&field.areas[i], position)
			switch {
			case claim > strongest+groundTieMeters:
				best, strongest = []contract.StationView{station}, claim
			case claim >= strongest-groundTieMeters:
				best = append(best, station)
			}
		}
	}
	switch {
	case len(best) == 0:
		return contract.StationView{}, false
	case len(best) == 1 || d.load == nil:
		return best[0], true
	}
	// Two positions published for one area, as Dallas has two for its east
	// side: either works the aircraft.
	return d.quietest(ctx, airport, best), true
}

// groundField is the field's areas, worked out once: the dataset does not
// change under a directory, and neither does the table.
func (d *Directory) groundField(facility string, airport navdata.Airport, published []contract.StationView) *groundField {
	if cached, ok := d.groundFields.Load(facility); ok {
		return cached.(*groundField)
	}
	positions, split, _ := runwayinuse.Ground(facility)
	field := groundAreas(airport, published, positions, split)
	d.groundFields.Store(facility, field)
	return field
}

// groundAreas divides a field between its published Ground positions, or
// answers nil where it is not divided by area.
func groundAreas(airport navdata.Airport, published []contract.StationView,
	positions []runwayinuse.GroundPosition, split runwayinuse.GroundSplit) *groundField {
	if len(published) < 2 || split.Divider == runwayinuse.DividerNone {
		return nil
	}
	said := make([]groundWords, len(published))
	for i, position := range positions {
		for j, station := range published {
			if station.FrequencyHz == position.Hz() {
				said[j] = groundWords{side: positions[i].Side, runways: positions[i].Runways}
			}
		}
	}
	if field := groundFrom(airport, published, said); field != nil {
		return field
	}
	for i, station := range published {
		label := groundLabel(airport, station)
		if byFunction(label) {
			return nil
		}
		said[i] = readGroundLabel(label)
	}
	if field := groundFrom(airport, published, said); field != nil {
		return field
	}
	return groundStripsOf(airport, published, split.Divider == runwayinuse.DividerPerpendicular)
}

// groundWords is what is said about one position: a side, its runways, or
// nothing.
type groundWords struct {
	side    string
	runways []string
}

func (w *groundWords) empty() bool { return w.side == "" && len(w.runways) == 0 }

// groundFrom is the field's areas from what is said about each position. One
// position may be left unsaid, and takes what the others leave: the dataset
// and the table are not always of the same cycle, and Denver's second
// frequency differs between them. More than one unsaid, sides mixed with
// runways, or a runway the field does not have, and nothing is believed.
func groundFrom(airport navdata.Airport, published []contract.StationView, said []groundWords) *groundField {
	unsaid, sides, runways := -1, 0, 0
	for i := range said {
		switch {
		case said[i].empty():
			if unsaid >= 0 {
				return nil
			}
			unsaid = i
		case said[i].side != "":
			sides++
		default:
			runways++
		}
	}
	if sides+runways == 0 || sides > 0 && runways > 0 {
		return nil
	}
	field := &groundField{kind: groundSides, middle: groundMiddle(airport)}
	if runways > 0 {
		field.kind = groundRunways
	}
	if !field.middle.Usable() {
		return nil
	}
	taken := map[string]bool{}
	var east, north float64
	for i, station := range published {
		if i == unsaid {
			continue
		}
		area := groundArea{hz: station.FrequencyHz}
		if field.kind == groundSides {
			bearing, compass := runwayinuse.GroundSides[said[i].side]
			area.centre, area.bearingDeg = !compass, bearing
			if compass {
				east, north = east+math.Sin(bearing*math.Pi/180), north+math.Cos(bearing*math.Pi/180)
			}
		}
		for _, name := range said[i].runways {
			runway, found := airport.Surface.FindRunway(name)
			if !found {
				return nil
			}
			taken[runway.Name()] = true
			area.runways = append(area.runways, runwayEnds(runway))
		}
		field.areas = append(field.areas, area)
	}
	if unsaid < 0 {
		field.sizeMiddle(airport, len(published))
		return field
	}
	rest := groundArea{hz: published[unsaid].FrequencyHz}
	if field.kind == groundSides {
		// Opposite the others together; the middle, where they cancel.
		rest.centre = math.Hypot(east, north) < 0.5
		rest.bearingDeg = math.Mod(math.Atan2(-east, -north)*180/math.Pi+360, 360)
	} else {
		for _, runway := range airport.Surface.Runways {
			if !taken[runway.Name()] {
				rest.runways = append(rest.runways, runwayEnds(runway))
			}
		}
		if len(rest.runways) == 0 {
			return nil
		}
	}
	field.areas = append(field.areas, rest)
	field.sizeMiddle(airport, len(published))
	return field
}

// sizeMiddle gives a position published as the centre its reach: far enough
// to hold its share of the stands, the ones nearest the middle. A fixed
// distance gave Toronto's Ground Center 170 of the field's 198 stands, because
// a terminal is the middle.
func (f *groundField) sizeMiddle(airport navdata.Airport, positions int) {
	f.middleMeters = groundMiddleMeters
	if f.kind != groundSides || len(airport.Stands) < positions {
		return
	}
	reach := make([]float64, 0, len(airport.Stands))
	for _, stand := range airport.Stands {
		at, strongest := geo.At(stand.LatitudeDeg, stand.LongitudeDeg), math.Inf(-1)
		for i := range f.areas {
			if !f.areas[i].centre {
				strongest = math.Max(strongest, f.claim(&f.areas[i], at))
			}
		}
		reach = append(reach, strongest)
	}
	sort.Float64s(reach)
	f.middleMeters = reach[len(reach)/positions]
}

// groundStripsOf divides a field nothing is published about into strips along
// its main runways, or across them: one per position in published order, from
// the left of the divider to the right, each holding as many stands as the
// next.
func groundStripsOf(airport navdata.Airport, published []contract.StationView, crosswise bool) *groundField {
	field := &groundField{kind: groundStrips, middle: groundMiddle(airport)}
	divider, found := mainRunwayBearing(airport.Surface.Runways)
	if !found || !field.middle.Usable() || len(airport.Stands) < 2*len(published) {
		return nil
	}
	if crosswise {
		divider = math.Mod(divider+90, 180)
	}
	field.dividerDeg = divider
	offsets := make([]float64, 0, len(airport.Stands))
	for _, stand := range airport.Stands {
		offsets = append(offsets, field.across(geo.At(stand.LatitudeDeg, stand.LongitudeDeg)))
	}
	sort.Float64s(offsets)
	from := math.Inf(-1)
	for i, station := range published {
		to := math.Inf(1)
		if i < len(published)-1 {
			cut := len(offsets) * (i + 1) / len(published)
			to = (offsets[cut-1] + offsets[cut]) / 2
		}
		field.areas = append(field.areas, groundArea{hz: station.FrequencyHz, from: from, to: to})
		from = to
	}
	return field
}

// mainRunwayBearing is the direction most of a field's runway length lies
// along, from 0 to 180 degrees. A field with 16L/34R, 16R/34L and 08/26 answers
// 160: the pair outweighs the one across it.
func mainRunwayBearing(runways []contract.Runway) (float64, bool) {
	var east, north float64
	for _, runway := range runways {
		ends := runwayEnds(runway)
		if !ends[0].Usable() || !ends[1].Usable() {
			continue
		}
		// Twice the bearing, so the two ways along one runway add up.
		twice := 2 * ends[0].BearingTo(ends[1]) * math.Pi / 180
		length := ends[0].SurfaceMeters(ends[1])
		east, north = east+length*math.Sin(twice), north+length*math.Cos(twice)
	}
	if math.Hypot(east, north) < 1 {
		return 0, false
	}
	return math.Mod(math.Atan2(east, north)*90/math.Pi+180, 180), true
}

func runwayEnds(runway contract.Runway) [2]geo.Point {
	return [2]geo.Point{
		geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg),
		geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg),
	}
}

// groundMiddle is the middle of the field as Ground works it: the median
// stand, which is where the terminal is, and the reference point where the
// field has no stands.
func groundMiddle(airport navdata.Airport) geo.Point {
	if len(airport.Stands) == 0 {
		return geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	}
	latitudes := make([]float64, 0, len(airport.Stands))
	longitudes := make([]float64, 0, len(airport.Stands))
	for _, stand := range airport.Stands {
		latitudes, longitudes = append(latitudes, stand.LatitudeDeg), append(longitudes, stand.LongitudeDeg)
	}
	sort.Float64s(latitudes)
	sort.Float64s(longitudes)
	return geo.At(latitudes[len(latitudes)/2], longitudes[len(longitudes)/2])
}

// groundLabel is the text the field publishes a position under: the source's
// own, and the position's name where the airport does not carry it.
func groundLabel(airport navdata.Airport, station contract.StationView) string {
	for _, frequency := range airport.Frequencies {
		if frequency.Hz == station.FrequencyHz && strings.TrimSpace(frequency.Name) != "" {
			return frequency.Name
		}
	}
	return station.Name
}

// labelSides are the words a published name puts a position on a side with.
var labelSides = map[string]string{
	"N": "north", "S": "south", "E": "east", "W": "west",
	"NE": "northeast", "NW": "northwest", "SE": "southeast", "SW": "southwest",
	"NORTH": "north", "SOUTH": "south", "EAST": "east", "WEST": "west",
	"NTH": "north", "STH": "south",
	"NORTHEAST": "northeast", "NORTHWEST": "northwest",
	"SOUTHEAST": "southeast", "SOUTHWEST": "southwest",
	"CENTER": runwayinuse.GroundCenter, "CENTRE": runwayinuse.GroundCenter, "CENTRAL": runwayinuse.GroundCenter,
}

// labelFunctions are the words of a position that works a kind of traffic and
// not a part of the field.
var labelFunctions = map[string]bool{
	"APRON": true, "RAMP": true, "PLANNER": true, "METERING": true, "TAXIING": true,
	"DEL": true, "DELIVERY": true, "CLEARANCE": true, "CLEARENCE": true,
	"ATIS": true, "OPS": true, "OPERATIONS": true, "INBOUND": true, "OUTBOUND": true,
	"ARRIVAL": true, "DEPARTURE": true,
}

// labelRunways finds runways written as a pair. A lone number is not read:
// "Ground 1" is the first position and not runway 01.
var labelRunways = regexp.MustCompile(`\d{1,2}[LRC]?/\d{1,2}[LRC]?`)

var labelWord = regexp.MustCompile(`[A-Z]+`)

// byFunction reports a name that says what the position does.
func byFunction(label string) bool {
	for _, word := range labelWord.FindAllString(strings.ToUpper(label), -1) {
		if labelFunctions[word] {
			return true
		}
	}
	return false
}

// readGroundLabel is what a published name says about where its position
// works: its runways, or one compass word, or nothing.
func readGroundLabel(label string) groundWords {
	upper := strings.ToUpper(label)
	if runways := labelRunways.FindAllString(upper, -1); len(runways) > 0 {
		return groundWords{runways: runways}
	}
	side := ""
	for _, word := range labelWord.FindAllString(upper, -1) {
		named, found := labelSides[word]
		if !found {
			continue
		}
		if side != "" && side != named {
			return groundWords{}
		}
		side = named
	}
	return groundWords{side: side}
}
