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
// may lie. The largest terminal areas published sit inside it — London's TMA
// eighty miles out from Luton — and the control areas over whole countries
// that the files also publish lie well beyond it.
const terminalReachNM = 100.0

// TerminalArea is the airspace a field's own approach and departure positions
// work, worked out from the published volumes over it.
//
// The hard part is that the class letter does not say which volumes those are,
// and reading it as if it did gets a whole country wrong. In the United States
// a terminal area is Class B or C rising from the surface — New York's Class B
// is the ground to 7,000 feet, Los Angeles' the ground to 10,000. In Canada
// Class B is not terminal at all: Ottawa's and Vancouver's both run 12,501 to
// 17,999 feet, which is low-level controlled airspace and a centre's to work.
// Both are "Class B named after the city" and only one of them is Terminal.
//
// What separates them is whether the column reaches the ground. A terminal area
// is the airspace an aircraft climbs into as it leaves the runway, so it
// connects to the surface airspace the tower owns; the low-level structure
// starts in the middle of the sky and belongs to whoever works the sky. So the
// rule reads floors rather than letters: take the volumes over this field, keep
// the ones of a single class that stack up from the tower's own zone without a
// gap, and where several classes qualify take the column that reaches highest.
//
// Nothing here decides who works the result. That is still the published
// frequency's own name.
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
			// The tower's own zone. It is not the terminal area, and it is
			// where the terminal area has to start from.
			if airspace.CeilingFt > surface {
				surface = airspace.CeilingFt
			}
			continue
		}
		if !airspace.controlled() {
			continue
		}
		if airspace.reachNM(latitude, longitude) > terminalReachNM {
			// A control area, not a terminal area. AUCKLAND CTA/C runs from
			// 1,500 feet to FL600 over 380 miles of New Zealand and the sea
			// west of it, and it stacked onto Gisborne's tower zone: Gisborne
			// Approach owned the sky AC21 crossed 200 miles out of Auckland,
			// and both the centre and the oceanic position handed it there.
			// Frankfurt's column reached 361 miles, Sydney's 470. A terminal
			// area is the sky round one field, and no volume reaching further
			// than this from it is one.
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
// "Without a gap" allows for the one the publisher leaves on purpose: a volume
// ending at 12,500 and the next beginning at 12,501 are adjacent, because a
// limit is inclusive at both ends and a foot of unowned sky is a rounding
// convention rather than a hole.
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
			// The column has stopped. Everything above this is somebody
			// else's, whatever it is called.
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
// It is the join, and it is deliberately one-directional. atc.dat remains the
// only authority for which role is worked on which channel, and this adds no
// position that was not already published: a field with no departure or
// approach frequency in its own apt.dat gets nothing here, however much
// airspace happens to sit over it. What the airspace file contributes is the
// boundary, which is the half atc.dat is missing — it names no TRACON at all
// over Canada, so the terminal positions Canadian fields publish owned no sky
// and could justify nothing.
//
// A field with a published terminal position and no terminal area over it gets
// nothing rather than a guess. Hamilton is that case and it is the right
// answer: it has a control zone of its own and sits under Toronto's terminal
// area, so there is no volume to give it and inventing one would hand it
// somebody else's sky.
//
// The volume belongs to the primary airport and nobody else. Class C airspace
// is designated around an airport with an operating control tower served by a
// radar approach control (AIM 3-2-4; FAA JO 7400.2), and that approach control
// works every satellite field under it. Gatineau is one: uncontrolled, inside
// Ottawa's Class C, and publishing Ottawa Terminal's 128.175 and 127.7 so its
// pilots can find them. Read as Gatineau's own approach control, it took
// Ottawa's terminal area, and a departure out of Ottawa was sent by the centre
// "back to Ottawa/Gatineau Approach". So a field with no tower is never given
// terminal airspace, and where towered fields share one column it goes to the
// one its core is drawn around.
//
// Only a field publishing a terminal position of its own can be that one. The
// Montreal column was drawn nearer to CSZ8, Sacre-Coeur hospital's helipad,
// than to Trudeau: it lists Montreal Tower's 119.9, so it read as towered, took
// the column, and having no departure or approach frequency to give it to,
// left Montreal with no terminal area at all. Departure at CYUL owned no sky,
// could climb nobody, and handed a departure to the centre at 3,000 feet.
func TerminalFacilities(airports map[string]*Airport, published []ControlledAirspace) []Facility {
	icaos := make([]string, 0, len(airports))
	for icao := range airports {
		icaos = append(icaos, icao)
	}
	sort.Strings(icaos)

	// Every volume has one owner: of the fields whose column it is part of,
	// the one the volume is designated for, and failing that the one nearest
	// the middle of it.
	//
	// Nearest alone was the rule until 30 November, and it put a field's own
	// terminal area under its neighbours. Two towered fields under one terminal
	// area stack different slices of it over themselves — Billy Bishop's zone
	// sits under Toronto's lower rings and Pearson's under its core — so their
	// columns were never the same column, both were "primary", and both owned
	// the 4,500-to-12,500-foot ring; ACA122 climbing out of Pearson was sent by
	// Toronto Center to Billy Bishop Approach and straight back, over and over.
	// Vancouver's five shelves, every one published as "VANCOUVER", went to
	// Vancouver, Boundary Bay and Victoria by which was nearest each shelf's
	// middle, and ACA252 climbing out of Vancouver was handed to Center at
	// 5,000 feet, to Boundary Bay Departure, to Victoria Approach and back.
	//
	// Terminal airspace is designated around a primary airport and delegated
	// to the approach control serving it, which works every satellite under it
	// (14 CFR 71 and FAA JO 7400.2, AIM 3-2-3 and 3-2-4; Transport Canada's
	// Designated Airspace Handbook). So of the fields under a volume, in order:
	//   - one the volume's published name designates, by the field's name or
	//     its city, before one it does not: "VANCOUVER" is Vancouver Intl's
	//     or Boundary Bay's (whose city is Vancouver), never Victoria's;
	//   - a civil field before a military one, because a base beside a city
	//     is under its terminal area rather than the reason for it: Las
	//     Vegas's is McCarran's and not Nellis's;
	//   - a field that is not the area's satellite before one that is: a field
	//     whose every terminal channel is published under the area's name,
	//     whose own name is not that name, and with a longer runway beside it
	//     under the area, as Boundary Bay publishes "VANCOUVER DEP" 132.3 for
	//     its pilots to find (AIM 3-2-4);
	//   - and the field nearest the middle of the whole area of that name, not
	//     of the one shelf: the area is drawn round the primary airport and the
	//     shelves are rings round it. Measured per shelf, Vancouver's outer
	//     shelves were nearer Boundary Bay's and Victoria's middles than
	//     Vancouver's.
	//
	// Each test was measured against the whole world's files, and these were
	// refused. A field's own name before its city gave Winnipeg's area to
	// "Winnipeg St. Andrews" over "James A Richardson Intl", and Manila's to
	// the harbour heliport. A satellite as any field whose channels carry
	// another field's name made DFW one: its "RGNL APP" is Regional Approach,
	// and X-Plane calls every regional airport "Rgnl". The longest runway on
	// its own gave Montreal's to Mirabel and Washington's to Andrews; it only
	// keeps a primary that publishes its area's name, as Ninoy Aquino
	// publishes "MANILA DEP", from being called a satellite. The middle of
	// the area on its own gave Vancouver's to Boundary Bay.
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

// usableAirportPosition refuses the positions a terminal area cannot be looked
// up from. Null island is a real coordinate and no airport is on it.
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
// volumes of that name in any field's column, each weighted by its size, so
// the rings drawn round the primary airport decide it and a small shelf off to
// one side — Toronto's 1,701-foot shelf over Billy Bishop — barely moves it.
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
// runway. Boundary Bay lists "VANCOUVER DEP" 132.3 and nothing else.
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
