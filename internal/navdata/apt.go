package navdata

import (
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Airport is everything the console reads about one airport.
type Airport struct {
	ICAO string `json:"icao"`
	// Former are identifiers the field had before the cycle renamed it, which
	// the simulator's own scenery may still use (renames.go).
	Former  []string `json:"former,omitempty"`
	IATA    string   `json:"iata,omitempty"`
	Name    string   `json:"name,omitempty"`
	City    string   `json:"city,omitempty"`
	Country string   `json:"country,omitempty"`
	// State is the province or state the dataset names ("Quebec"), where it
	// names one.
	State        string  `json:"state,omitempty"`
	ElevationFt  float64 `json:"elevation_ft"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
	// TransitionAltFt and TransitionLevelFt are published per airport. Zero
	// means the source gives none.
	TransitionAltFt   float64 `json:"transition_alt_ft,omitempty"`
	TransitionLevelFt float64 `json:"transition_level_ft,omitempty"`

	// Origin and Label record which file won this airport, because an operator
	// needs to see when a scenery package has redrawn a field.
	Origin Origin `json:"origin"`
	Label  string `json:"label"`

	Frequencies []Frequency `json:"frequencies,omitempty"`
	Stands      []Stand     `json:"stands,omitempty"`
	Flows       []Flow      `json:"flows,omitempty"`
	// Procedures are the published instrument procedures for this field. They
	// live on the airport rather than in a chunk of their own because
	// everything that asks for them already has the airport.
	Procedures []contract.Procedure `json:"procedures,omitempty"`
	// Surface is the taxi graph a ground controller works, derived once per
	// build rather than in a pilot's turn.
	Surface contract.Surface `json:"surface"`
	// Localizers are the published localizers, from the Navigraph export
	// where the installation has one.
	Localizers []contract.Localizer `json:"localizers,omitempty"`
}

// Stand is one startup location: a gate, a hangar, a tie-down.
type Stand struct {
	Name         string   `json:"name"`
	LatitudeDeg  float64  `json:"latitude_deg"`
	LongitudeDeg float64  `json:"longitude_deg"`
	HeadingDeg   float64  `json:"heading_deg"`
	Kind         string   `json:"kind,omitempty"`
	Classes      []string `json:"classes,omitempty"`
	// Width is the ICAO aerodrome reference code the stand accepts.
	Width string `json:"width,omitempty"`
	// Operation is who uses the stand, blank where the field does not say.
	Operation string `json:"operation,omitempty"`
}

// Flow is one authored ATC traffic flow: the runway configuration a facility
// uses in a given wind.
type Flow struct {
	Name string `json:"name"`
	// Winds are the winds this flow is used in: any one of them. A field often
	// writes two, such as any light wind and its own side of the compass.
	Winds []FlowWind `json:"winds,omitempty"`
	// CeilingFt and VisibilitySM are the least ceiling, in feet above the
	// field, and visibility, in statute miles, the flow is used in. Zero is any.
	CeilingFt    float64 `json:"ceiling_ft,omitempty"`
	VisibilitySM float64 `json:"visibility_sm,omitempty"`
	// Hours are when the flow is used: any one of them. None is all day.
	Hours   []FlowHours `json:"hours,omitempty"`
	Runways []FlowRule  `json:"runways,omitempty"`
}

// FlowHours is one time rule of a flow, in minutes after midnight UTC. It wraps
// through midnight where it ends before it starts.
type FlowHours struct {
	FromMin int `json:"from_min"`
	ToMin   int `json:"to_min"`
}

// FlowWind is one wind rule of a flow: between two directions, clockwise, and
// no faster than a speed, zero being any.
type FlowWind struct {
	FromDeg float64 `json:"from_deg"`
	ToDeg   float64 `json:"to_deg"`
	MaxKts  float64 `json:"max_kts,omitempty"`
}

// FlowRule is one runway's part in a flow.
type FlowRule struct {
	Runway string `json:"runway"`
	// FrequencyHz is the departure frequency the field publishes for this
	// runway in this flow, which says which of several departure positions a
	// departure off it calls. Zero where the row names none.
	FrequencyHz contract.FrequencyHz `json:"frequency_hz,omitempty"`
	Operations  []string             `json:"operations,omitempty"`
	Classes     []string             `json:"classes,omitempty"`
}

// taxiNode is a row-1201 point before it becomes part of a surface.
type taxiNode struct {
	id           int
	latitudeDeg  float64
	longitudeDeg float64
	name         string
}

// taxiEdge is a row-1202 segment plus the runway zones its 1204 rows named.
type taxiEdge struct {
	from, to int
	oneway   bool
	onRunway bool
	// runway is the pavement name when the edge is runway surface.
	runway string
	// taxiway is what a pilot is told to follow. It is often empty: short
	// connectors between named taxiways carry no name at all.
	taxiway string
	// zones are the runways whose protected area this segment lies in. The hold
	// line is painted where a segment inside the zone meets one outside it.
	zones []string
}

// ParseAirports reads every airport in one apt.dat into the map and returns how
// many it added.
//
// Airports already present are not replaced, so feeding custom scenery before
// the global file gives X-Plane's own precedence: the package an operator
// installed wins.
func ParseAirports(text string, source Source, into map[string]*Airport) int {
	added := 0
	var block []string
	flush := func() {
		if len(block) == 0 {
			return
		}
		icao := headerICAO(block[0])
		if icao != "" {
			if _, exists := into[icao]; !exists {
				airport := parseAirport(block, source)
				if airport != nil {
					into[icao] = airport
					added++
				}
			}
		}
		block = block[:0]
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, "\r")
		code := rowCode(line)
		switch code {
		case "1", "16", "17":
			flush()
			block = append(block, line)
		case "99":
			flush()
		default:
			if len(block) > 0 {
				block = append(block, line)
			}
		}
	}
	flush()
	return added
}

func rowCode(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	end := strings.IndexAny(trimmed, " \t")
	if end < 0 {
		return trimmed
	}
	return trimmed[:end]
}

// headerICAO reads the identifier out of an airport header row. Row 1 is a land
// airport, 16 a seaplane base and 17 a heliport; all three carry the identifier
// in the same place.
func headerICAO(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return ""
	}
	return strings.ToUpper(fields[4])
}

func parseAirport(block []string, source Source) *Airport {
	header := strings.Fields(block[0])
	if len(header) < 5 {
		return nil
	}
	airport := &Airport{
		ICAO:        strings.ToUpper(header[4]),
		ElevationFt: number(field(header, 1)),
		Origin:      source.Origin,
		Label:       source.Label,
	}
	if len(header) > 5 {
		airport.Name = strings.Join(header[5:], " ")
	}

	var nodes []taxiNode
	var edges []taxiEdge
	var stands []Stand
	var flows []Flow
	var painted paintedRow

	for _, line := range block[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "100":
			if runway, ok := parseRunway(fields); ok {
				airport.Surface.Runways = append(airport.Surface.Runways, runway)
			}
		case "1050", "1051", "1052", "1053", "1054", "1055", "1056":
			if frequency, ok := parseFrequency(fields, fields[0], 1000); ok {
				airport.Frequencies = append(airport.Frequencies, frequency)
			}
		case "50", "51", "52", "53", "54", "55", "56":
			// The pre-1050 rows carry the same meaning at a hundredth of the
			// resolution, so they are normalised onto the modern code.
			if frequency, ok := parseFrequency(fields, "10"+fields[0], 100); ok {
				airport.Frequencies = append(airport.Frequencies, frequency)
			}
		case "110", "111", "112", "113", "114", "115", "116", "120", "130":
			painted.read(fields)
		case "1201":
			if node, ok := parseTaxiNode(fields); ok {
				nodes = append(nodes, node)
			}
		case "1202":
			if edge, ok := parseTaxiEdge(fields); ok {
				edges = append(edges, edge)
			}
		case "1204":
			// A zone row qualifies the edge above it. Only a departure or
			// arrival zone is the runway's protected area, where its hold line
			// is painted. An "ils" zone is the localizer's critical area, which
			// can cover a parallel taxiway with no way onto the runway.
			if len(edges) > 0 && len(fields) >= 3 && fields[1] != "ils" {
				edges[len(edges)-1].zones = append(edges[len(edges)-1].zones,
					strings.Split(fields[2], ",")...)
			}
		case "1300":
			if stand, ok := parseStand(fields); ok {
				stands = append(stands, stand)
			}
		case "1301":
			if len(stands) > 0 {
				stand := &stands[len(stands)-1]
				stand.Width = field(fields, 1)
				// "none" is the file saying nothing about who uses the stand,
				// which is kept as a blank so it is not read as a use of its
				// own.
				if operation := field(fields, 2); operation != "none" {
					stand.Operation = operation
				}
			}
		case "1302":
			applyMetadata(airport, fields)
		case "1000":
			flows = append(flows, Flow{Name: strings.Join(fields[1:], " ")})
		case "1001":
			if len(flows) > 0 && len(fields) >= 5 {
				flow := &flows[len(flows)-1]
				flow.Winds = append(flow.Winds, FlowWind{
					FromDeg: number(fields[2]), ToDeg: number(fields[3]), MaxKts: number(fields[4])})
			}
		case "1002":
			if len(flows) > 0 && len(fields) >= 3 {
				flows[len(flows)-1].CeilingFt = number(fields[2])
			}
		case "1003":
			if len(flows) > 0 && len(fields) >= 3 {
				flows[len(flows)-1].VisibilitySM = number(fields[2])
			}
		case "1004":
			if len(flows) > 0 && len(fields) >= 3 {
				from, fromOK := clockMinutes(fields[1])
				to, toOK := clockMinutes(fields[2])
				if fromOK && toOK {
					flow := &flows[len(flows)-1]
					flow.Hours = append(flow.Hours, FlowHours{FromMin: from, ToMin: to})
				}
			}
		case "1110":
			if len(flows) > 0 && len(fields) >= 4 {
				// The frequency is written in kilohertz, "124650"; zero is a
				// runway use that names none.
				rule := FlowRule{
					Runway:     field(fields, 1),
					Operations: splitList(field(fields, 3)),
					Classes:    splitList(field(fields, 4)),
				}
				if khz := number(field(fields, 2)); khz >= 118000 && khz <= 137000 {
					rule.FrequencyHz = contract.FrequencyHz(int64(math.Round(khz)) * 1000)
				}
				flows[len(flows)-1].Runways = append(flows[len(flows)-1].Runways, rule)
			}
		}
	}

	airport.Stands = stands
	airport.Flows = flows
	airport.Surface.AirportID = airport.ICAO
	airport.Surface.Name = airport.Name
	standard := contract.StandardOf(airport.Country)
	buildSurface(&airport.Surface, nodes, edges, stands, painted.lines, func(runway *contract.Runway) float64 {
		return holdingDistanceM(runway, standard, airport.ElevationFt)
	})
	if airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0 {
		airport.LatitudeDeg, airport.LongitudeDeg = surfaceCentre(airport.Surface)
	}
	return airport
}

// clockMinutes reads a time of day written "1930", in minutes after midnight.
// Midnight at the end of a day is 2400.
func clockMinutes(hhmm string) (int, bool) {
	value, err := strconv.Atoi(hhmm)
	if err != nil || value < 0 || value > 2400 || value%100 > 59 {
		return 0, false
	}
	return value/100*60 + value%100, true
}

func applyMetadata(airport *Airport, fields []string) {
	if len(fields) < 3 {
		return
	}
	value := strings.Join(fields[2:], " ")
	switch fields[1] {
	case "city":
		airport.City = value
	case "country":
		airport.Country = value
	case "state":
		airport.State = value
	case "iata_code":
		airport.IATA = strings.ToUpper(value)
	case "datum_lat":
		airport.LatitudeDeg = number(value)
	case "datum_lon":
		airport.LongitudeDeg = number(value)
	case "transition_alt":
		airport.TransitionAltFt = number(value)
	case "transition_level":
		airport.TransitionLevelFt = number(value)
	}
}

// parseRunway reads a land runway. Both thresholds are named and positioned in
// the same row.
func parseRunway(fields []string) (contract.Runway, bool) {
	if len(fields) < 20 {
		return contract.Runway{}, false
	}
	first := contract.RunwayEnd{
		Ident:        strings.ToUpper(field(fields, 8)),
		LatitudeDeg:  number(field(fields, 9)),
		LongitudeDeg: number(field(fields, 10)),
	}
	second := contract.RunwayEnd{
		Ident:        strings.ToUpper(field(fields, 17)),
		LatitudeDeg:  number(field(fields, 18)),
		LongitudeDeg: number(field(fields, 19)),
	}
	if first.Ident == "" || second.Ident == "" {
		return contract.Runway{}, false
	}
	return contract.Runway{
		Ends:    []contract.RunwayEnd{first, second},
		WidthFt: number(field(fields, 1)) * 3.280839895,
	}, true
}

func parseFrequency(fields []string, code string, divisor float64) (Frequency, bool) {
	if len(fields) < 2 {
		return Frequency{}, false
	}
	raw := number(fields[1])
	if raw <= 0 {
		return Frequency{}, false
	}
	name := strings.Join(fields[2:], " ")
	// Rounded, not truncated: 133200 / 1000 * 1e6 is 133199999.99999999 in
	// floating point, and a channel one hertz off matches nothing the cockpit
	// is tuned to.
	hz := contract.FrequencyHz(math.Round(raw / divisor * 1_000_000))
	if divisor == 100 {
		// The older rows are in ten kilohertz, with the same rule for the last
		// digit of a 25 kHz channel as atc.dat.
		hz = tenKilohertz(raw)
	}
	return Frequency{
		Service: classify(code, name), Name: name, Hz: hz, Code: code,
	}, true
}

func parseTaxiNode(fields []string) (taxiNode, bool) {
	if len(fields) < 5 {
		return taxiNode{}, false
	}
	id, err := strconv.Atoi(field(fields, 4))
	if err != nil {
		return taxiNode{}, false
	}
	return taxiNode{
		id: id, latitudeDeg: number(fields[1]), longitudeDeg: number(fields[2]),
		name: strings.Join(fields[min(5, len(fields)):], " "),
	}, true
}

func parseTaxiEdge(fields []string) (taxiEdge, bool) {
	if len(fields) < 5 {
		return taxiEdge{}, false
	}
	from, errFrom := strconv.Atoi(fields[1])
	to, errTo := strconv.Atoi(fields[2])
	if errFrom != nil || errTo != nil {
		return taxiEdge{}, false
	}
	// Field four is the surface kind, and for a taxiway it carries the ICAO
	// width class after an underscore: "taxiway_E" is a taxiway wide enough for
	// a code E aircraft, not a taxiway named E. The name is the next field.
	kind := field(fields, 4)
	name := strings.TrimSpace(strings.Join(fields[min(5, len(fields)):], " "))
	edge := taxiEdge{
		from: from, to: to,
		oneway: strings.EqualFold(field(fields, 3), "oneway"),
	}
	if strings.HasPrefix(kind, "runway") {
		edge.onRunway, edge.runway = true, name
		return edge, true
	}
	edge.taxiway = name
	return edge, true
}

func parseStand(fields []string) (Stand, bool) {
	if len(fields) < 6 {
		return Stand{}, false
	}
	return Stand{
		LatitudeDeg: number(fields[1]), LongitudeDeg: number(fields[2]),
		HeadingDeg: number(fields[3]), Kind: field(fields, 4),
		Classes: splitList(field(fields, 5)),
		Name:    strings.TrimSpace(strings.Join(fields[min(6, len(fields)):], " ")),
	}, true
}

func splitList(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return strings.Split(value, "|")
}

func field(fields []string, index int) string {
	if index < len(fields) {
		return fields[index]
	}
	return ""
}

func number(value string) float64 {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}
	return parsed
}
