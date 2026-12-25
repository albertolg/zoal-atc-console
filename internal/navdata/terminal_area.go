package navdata

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// terminalReachNM is how far from its field any part of a terminal-area volume
// may lie. The largest published terminal areas are inside it, London's TMA at
// eighty miles from Luton, and the control areas over whole countries that the
// files also publish lie well beyond it.
const terminalReachNM = 100.0

// TerminalArea is the airspace a field's own approach and departure positions
// work, worked out from the published volumes over it.
//
// The class letter does not say which volumes those are. In the United States a
// terminal area is Class B or C rising from the surface. In Canada Class B runs
// from 12,501 to 17,999 feet, which is low-level controlled airspace and a
// centre's to work.
//
// What separates them is whether the column reaches the ground. A terminal area
// is the airspace an aircraft climbs into as it leaves the runway, so it
// connects to the surface airspace the tower owns. So the rule reads floors
// rather than letters: take the volumes over this field, keep the ones of a
// single class that stack up from the tower's own zone without a gap, and where
// several classes qualify take the column that reaches highest.
//
// Who works the result is still decided by the published frequency's own name.
func TerminalArea(over []ControlledAirspace, latitude, longitude float64) ([]Volume, bool) {
	column, found := terminalColumn(over, latitude, longitude)
	if !found {
		return nil, false
	}
	volumes := make([]Volume, 0, len(column))
	for _, airspace := range column {
		volumes = append(volumes, airspace.volume())
	}
	return volumes, true
}

// terminalColumn is TerminalArea with each volume's published name kept.
func terminalColumn(over []ControlledAirspace, latitude, longitude float64) ([]ControlledAirspace, bool) {
	surface := 0.0
	var candidates []ControlledAirspace
	for _, airspace := range over {
		if !airspace.encloses(latitude, longitude) {
			continue
		}
		if airspace.controlZone() {
			// The tower's own zone, which is where the terminal area has to
			// start from.
			if airspace.CeilingFt > surface {
				surface = airspace.CeilingFt
			}
			continue
		}
		if !airspace.controlled() {
			continue
		}
		if airspace.reachNM(latitude, longitude) > terminalReachNM {
			// A control area, not a terminal area. Some control areas start low
			// enough to stack onto a small field's tower zone, and would give
			// that field's approach position sky hundreds of miles away.
			continue
		}
		candidates = append(candidates, airspace)
	}

	best, bestCeiling, found := []ControlledAirspace(nil), 0.0, false
	for _, class := range classesOf(candidates) {
		column, ceiling, stacked := columnFrom(candidates, class, surface)
		if !stacked {
			continue
		}
		if !found || ceiling > bestCeiling {
			best, bestCeiling, found = column, ceiling, true
		}
	}
	return best, found
}

// columnFrom stacks one class of airspace up from the surface, and reports how
// high it got.
//
// "Without a gap" allows for the foot the publisher leaves on purpose: a volume
// ending at 12,500 and the next beginning at 12,501 are adjacent.
func columnFrom(candidates []ControlledAirspace, class string, surface float64) ([]ControlledAirspace, float64, bool) {
	stack := make([]ControlledAirspace, 0, len(candidates))
	for _, airspace := range candidates {
		if airspace.Class == class {
			stack = append(stack, airspace)
		}
	}
	sortByFloor(stack)

	reach, column := surface, make([]ControlledAirspace, 0, len(stack))
	for _, airspace := range stack {
		if airspace.FloorFt > reach+1 {
			// The column has stopped. Everything above this is somebody else's.
			break
		}
		column = append(column, airspace)
		if airspace.CeilingFt > reach {
			reach = airspace.CeilingFt
		}
	}
	if len(column) == 0 || reach <= surface {
		return nil, 0, false
	}
	return column, reach, true
}

func classesOf(airspaces []ControlledAirspace) []string {
	seen := map[string]bool{}
	var out []string
	for _, airspace := range airspaces {
		if !seen[airspace.Class] {
			seen[airspace.Class] = true
			out = append(out, airspace.Class)
		}
	}
	return out
}

func sortByFloor(airspaces []ControlledAirspace) {
	sort.SliceStable(airspaces, func(left, right int) bool {
		if airspaces[left].FloorFt != airspaces[right].FloorFt {
			return airspaces[left].FloorFt < airspaces[right].FloorFt
		}
		// A wider slab first, so a field with two volumes off the same floor
		// stacks the one that reaches higher.
		return airspaces[left].CeilingFt > airspaces[right].CeilingFt
	})
}

// TerminalFacilities gives a field's published approach and departure positions
// the airspace they actually work.
//
// atc.dat remains the only authority for which role is worked on which channel,
// and this adds no position that was not already published: a field with no
// departure or approach frequency in its own apt.dat gets nothing here. The
// airspace file contributes the boundary, which atc.dat lacks wherever it names
// no TRACON, as over all of Canada.
//
// A field with a published terminal position and no terminal area over it gets
// nothing rather than a guess. It may sit under a neighbour's terminal area,
// and an invented volume would be somebody else's sky.
//
// The volume belongs to the primary airport only. Class C airspace is
// designated around an airport with an operating control tower served by a
// radar approach control (AIM 3-2-4; FAA JO 7400.2), and that approach control
// works every satellite field under it. A satellite may publish the approach
// control's channels so its pilots can find them, which does not make it the
// owner. So a field with no tower is never given terminal airspace, and where
// towered fields share a volume one of them is chosen, below.
//
// Only a field publishing a terminal position of its own can be chosen. A
// heliport may list the city tower's frequency and so read as towered, and if
// it took the volume there would be no position to give it to.
func TerminalFacilities(airports map[string]*Airport, published []ControlledAirspace) []Facility {
	icaos := make([]string, 0, len(airports))
	for icao := range airports {
		icaos = append(icaos, icao)
	}
	sort.Strings(icaos)

	// Every volume has one owner among the fields whose column it is part of.
	// Two towered fields under one terminal area stack different slices of it
	// over themselves, so without a single owner both would own the shared
	// rings and an aircraft would be handed back and forth.
	//
	// Terminal airspace is designated around a primary airport and delegated to
	// the approach control serving it, which works every satellite under it (14
	// CFR 71 and FAA JO 7400.2, AIM 3-2-3 and 3-2-4; Transport Canada's
	// Designated Airspace Handbook). So of the fields under a volume, in order:
	//   - one the volume's published name designates, by the field's name or
	//     its city, before one it does not;
	//   - a civil field before a military one, because a base beside a city is
	//     under its terminal area rather than the reason for it;
	//   - a field that is not the area's satellite before one that is
	//     (satelliteOf);
	//   - and the field nearest the middle of the whole area of that name, not
	//     of the one shelf: the shelves are rings drawn round the primary
	//     airport, and an outer one can be nearer a satellite.
	//
	// Simpler tests fail on real fields. The city has to count as well as the
	// field's own name, because a primary is often named for a person while a
	// satellite carries the city's name. The longest runway alone picks a
	// distant or military field over the primary, so it only serves to keep a
	// primary that publishes its area's name from being called a satellite.
	// Distance from the middle alone can pick a satellite.
	type claim struct {
		icao      string
		named     bool
		military  bool
		satellite bool
		away      float64
	}
	better := func(a, b claim) bool {
		if a.named != b.named {
			return a.named
		}
		if a.military != b.military {
			return !a.military
		}
		if a.satellite != b.satellite {
			return !a.satellite
		}
		if a.away != b.away {
			return a.away < b.away
		}
		return a.icao < b.icao
	}
	columns := map[string][]ControlledAirspace{}
	for _, icao := range icaos {
		airport := airports[icao]
		if !primaryCandidate(airport) {
			continue
		}
		if column, area := terminalColumn(published, airport.LatitudeDeg, airport.LongitudeDeg); area {
			columns[icao] = column
		}
	}
	cores := areaCores(columns)
	longest := longestUnder(columns, airports)
	owner := map[string]claim{}
	for _, icao := range icaos {
		airport := airports[icao]
		for _, airspace := range columns[icao] {
			core := cores[airspace.Name]
			candidate := claim{
				icao: icao, named: designates(airspace.Name, airport), military: military(airport),
				satellite: satelliteOf(airspace.Name, airport, longest[airspace.Name]),
				away:      roughRangeNM(airport.LatitudeDeg, airport.LongitudeDeg, core.LatitudeDeg, core.LongitudeDeg),
			}
			key := columnKey([]Volume{airspace.volume()})
			if current, taken := owner[key]; !taken || better(candidate, current) {
				owner[key] = candidate
			}
		}
	}

	var out []Facility
	for _, icao := range icaos {
		airport := airports[icao]
		byRole := terminalFrequencies(airport)
		var column []Volume
		for _, airspace := range columns[icao] {
			volume := airspace.volume()
			if owner[columnKey([]Volume{volume})].icao == icao {
				column = append(column, volume)
			}
		}
		if len(column) == 0 {
			continue
		}
		for _, role := range []contract.Role{contract.RoleApproach, contract.RoleDeparture} {
			frequencies := byRole[role]
			if len(frequencies) == 0 {
				continue
			}
			out = append(out, Facility{
				Name: airport.Name, FacilityID: airport.ICAO, ICAO: airport.ICAO,
				Role: role, Published: "airspace", Frequencies: frequencies,
				TransitionAltFt: airport.TransitionAltFt, Airspace: column,
			})
		}
	}
	return out
}

// terminalFrequencies is a field's own published departure and approach
// channels, by role.
func terminalFrequencies(airport *Airport) map[contract.Role][]contract.FrequencyHz {
	byRole := map[contract.Role][]contract.FrequencyHz{}
	for _, frequency := range airport.Frequencies {
		role, controlled := frequency.Service.Role()
		if !controlled {
			continue
		}
		if role != contract.RoleDeparture && role != contract.RoleApproach {
			continue
		}
		byRole[role] = append(byRole[role], frequency.Hz)
	}
	if len(byRole[contract.RoleDeparture]) == 0 && len(byRole[contract.RoleApproach]) > 0 {
		// The approach control works the departures too: see
		// approachWorksDepartures.
		byRole[contract.RoleDeparture] = byRole[contract.RoleApproach]
	}
	return byRole
}

// primaryCandidate is a field that can own terminal airspace at all: a tower
// of its own, a terminal position of its own, and a position to look from.
func primaryCandidate(airport *Airport) bool {
	return airport != nil && usableAirportPosition(airport) && towered(airport) &&
		len(terminalFrequencies(airport)) > 0
}

// usableAirportPosition refuses positions a terminal area cannot be looked up
// from. No airport is at 0, 0, which is what a record with no position reads
// as.
func usableAirportPosition(airport *Airport) bool {
	if airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0 {
		return false
	}
	return airport.LatitudeDeg >= -90 && airport.LatitudeDeg <= 90 &&
		airport.LongitudeDeg >= -180 && airport.LongitudeDeg <= 180
}

// towered reports whether a field publishes a control tower of its own, which
// is what makes it a primary airport rather than a satellite under somebody
// else's terminal area.
func towered(airport *Airport) bool {
	for _, frequency := range airport.Frequencies {
		if role, controlled := frequency.Service.Role(); controlled && role == contract.RoleTower {
			return true
		}
	}
	return false
}

// designates reports that a volume's published name is the field's: every
// distinctive word of the name is a word of the field's own name or of its
// city. "VANCOUVER" designates Vancouver Intl, and Boundary Bay, whose city is
// Vancouver; "OTTAWA" designates Ottawa Macdonald-Cartier. A name made only of
// generic airspace words designates nothing.
func designates(volumeName string, airport *Airport) bool {
	stem := airspaceNameWords(volumeName)
	if len(stem) == 0 {
		return false
	}
	own := map[string]bool{}
	for _, word := range airspaceNameWords(airport.Name + " " + airport.City) {
		own[word] = true
	}
	for _, word := range stem {
		if !own[word] {
			return false
		}
	}
	return true
}

// military reports a field its published name says is a military one.
func military(airport *Airport) bool {
	words := airspaceNameWords(airport.Name)
	for index, word := range words {
		if militaryWords[word] {
			return true
		}
		if word == "AIR" && index+1 < len(words) && (words[index+1] == "BASE" || words[index+1] == "FORCE") {
			return true
		}
	}
	return false
}

var militaryWords = map[string]bool{
	"AFB": true, "AAF": true, "AB": true, "NAS": true, "NAF": true, "ANGB": true,
	"ARB": true, "MCAS": true, "NS": true, "AHP": true, "ARMY": true, "CFB": true,
}

// areaCores is the middle of each named terminal area: the middles of the
// volumes of that name in any field's column, each weighted by its size, so the
// rings drawn round the primary airport decide it and a small shelf off to one
// side barely moves it.
func areaCores(columns map[string][]ControlledAirspace) map[string]Point {
	type piece struct {
		middle Point
		size   float64
	}
	pieces := map[string]map[string]piece{}
	for _, column := range columns {
		for _, airspace := range column {
			if pieces[airspace.Name] == nil {
				pieces[airspace.Name] = map[string]piece{}
			}
			airspaceVolume := airspace.volume()
			box := airspaceVolume.box()
			pieces[airspace.Name][columnKey([]Volume{airspace.volume()})] = piece{
				middle: airspace.middle(),
				size:   math.Max((box.maxLat-box.minLat)*(box.maxLon-box.minLon), 1e-9),
			}
		}
	}
	cores := map[string]Point{}
	for name, area := range pieces {
		keys := make([]string, 0, len(area))
		for key := range area {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var latitude, longitude, total float64
		for _, key := range keys {
			latitude += area[key].middle.LatitudeDeg * area[key].size
			longitude += area[key].middle.LongitudeDeg * area[key].size
			total += area[key].size
		}
		cores[name] = Point{LatitudeDeg: latitude / total, LongitudeDeg: longitude / total}
	}
	return cores
}

// columnKey identifies a terminal column, so two fields under the same one can
// be told apart from two fields under different ones.
func columnKey(column []Volume) string {
	var key strings.Builder
	for _, volume := range column {
		_, _ = fmt.Fprintf(&key, "%.0f-%.0f:%d", volume.FloorFt, volume.CeilingFt, len(volume.Points))
		if len(volume.Points) > 0 {
			_, _ = fmt.Fprintf(&key, "@%.4f,%.4f", volume.Points[0].LatitudeDeg, volume.Points[0].LongitudeDeg)
		}
		key.WriteString(";")
	}
	return key.String()
}

// longestUnder is, for each named terminal area, the runway lengths of the
// fields under it, longest first, with the field each belongs to.
func longestUnder(columns map[string][]ControlledAirspace, airports map[string]*Airport) map[string][]fieldRunway {
	under := map[string]map[string]bool{}
	for icao, column := range columns {
		for _, airspace := range column {
			if under[airspace.Name] == nil {
				under[airspace.Name] = map[string]bool{}
			}
			under[airspace.Name][icao] = true
		}
	}
	out := map[string][]fieldRunway{}
	for name, fields := range under {
		for icao := range fields {
			out[name] = append(out[name], fieldRunway{icao: icao, nm: longestRunwayNM(airports[icao])})
		}
		sort.Slice(out[name], func(i, j int) bool {
			if out[name][i].nm != out[name][j].nm {
				return out[name][i].nm > out[name][j].nm
			}
			return out[name][i].icao < out[name][j].icao
		})
	}
	return out
}

type fieldRunway struct {
	icao string
	nm   float64
}

// satelliteOf reports a field publishing the area's approach control as its
// own: every terminal channel it lists is labelled with the area's name, its
// own name is not that name, and another field under the area has a longer
// runway (AIM 3-2-4).
func satelliteOf(areaName string, airport *Airport, under []fieldRunway) bool {
	stem := airspaceNameWords(areaName)
	if len(stem) == 0 || allIn(stem, airspaceNameWords(airport.Name)) {
		return false
	}
	labelled := 0
	for _, frequency := range airport.Frequencies {
		role, controlled := frequency.Service.Role()
		if !controlled || (role != contract.RoleApproach && role != contract.RoleDeparture) {
			continue
		}
		if !allIn(stem, airspaceNameWords(frequency.Name)) {
			return false
		}
		labelled++
	}
	if labelled == 0 {
		return false
	}
	own := longestRunwayNM(airport)
	for _, other := range under {
		if other.icao != airport.ICAO && other.nm > own {
			return true
		}
	}
	return false
}

func allIn(words, in []string) bool {
	set := map[string]bool{}
	for _, word := range in {
		set[word] = true
	}
	for _, word := range words {
		if !set[word] {
			return false
		}
	}
	return true
}

// longestRunwayNM is the length of the field's longest runway, from its two
// ends.
func longestRunwayNM(airport *Airport) float64 {
	if airport == nil {
		return 0
	}
	longest := 0.0
	for _, runway := range airport.Surface.Runways {
		if len(runway.Ends) != 2 {
			continue
		}
		first, second := runway.Ends[0], runway.Ends[1]
		point := geo.At(first.LatitudeDeg, first.LongitudeDeg)
		longest = math.Max(longest, point.
			DistanceNM(geo.At(second.LatitudeDeg, second.LongitudeDeg)))
	}
	return longest
}

// airspaceNameWords is a name's distinctive words, upper case, without the words that
// say what kind of airspace or airport it is.
func airspaceNameWords(name string) []string {
	words := strings.FieldsFunc(strings.ToUpper(foldAccents(name)), func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
	out := words[:0]
	for _, word := range words {
		if len(word) < 2 || genericAirspaceWords[word] {
			continue
		}
		out = append(out, word)
	}
	return out
}

var genericAirspaceWords = map[string]bool{
	"CTR": true, "CTA": true, "TMA": true, "TCA": true, "TMZ": true, "CAE": true,
	"TNA": true, "CLASS": true, "SECTOR": true, "AREA": true, "TERMINAL": true,
	"CONTROL": true, "ZONE": true, "INTL": true, "INTERNATIONAL": true,
	"AIRPORT": true, "APP": true, "APPROACH": true, "DEP": true, "DEPARTURE": true,
	"OUTER": true, "INNER": true, "NORTH": true, "SOUTH": true, "EAST": true,
	"WEST": true, "PART": true, "MSL": true,
}

// foldAccents writes a name's accented letters plain, so "Göteborg" is the
// GOTEBORG the airspace file publishes.
func foldAccents(name string) string {
	return accentFolder.Replace(name)
}

var accentFolder = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"Á", "A", "À", "A", "Â", "A", "Ä", "A", "Ã", "A", "Å", "A",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "É", "E", "È", "E", "Ê", "E", "Ë", "E",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "Í", "I", "Î", "I", "Ï", "I",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"Ó", "O", "Ò", "O", "Ô", "O", "Ö", "O", "Õ", "O", "Ø", "O",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "Ú", "U", "Ù", "U", "Û", "U", "Ü", "U",
	"ç", "c", "Ç", "C", "ñ", "n", "Ñ", "N", "ß", "ss",
)
