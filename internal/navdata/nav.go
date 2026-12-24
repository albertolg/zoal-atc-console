package navdata

import (
	"strconv"
	"strings"
)

// The navigation files share a shape: a byte-order line, a version line, then
// one record per line until a "99" terminator. Fields are whitespace separated
// and the trailing ones are a printed name.

// Fix is a named point in the sky.
type Fix struct {
	Ident        string  `json:"ident"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
	// Terminal is the airport a fix belongs to, or empty for an enroute fix,
	// which the file writes as ENRT.
	Terminal string `json:"terminal,omitempty"`
	Region   string `json:"region,omitempty"`
}

// NavaidKind is what kind of transmitter a navaid is. The numbers are the row
// codes X-Plane uses.
type NavaidKind int

const (
	NavaidNDB NavaidKind = 2
	NavaidVOR NavaidKind = 3

	NavaidDMEStandalone NavaidKind = 13
)

// Navaid is one transmitter.
type Navaid struct {
	Kind         NavaidKind `json:"kind"`
	Ident        string     `json:"ident"`
	Name         string     `json:"name,omitempty"`
	LatitudeDeg  float64    `json:"latitude_deg"`
	LongitudeDeg float64    `json:"longitude_deg"`
	ElevationFt  float64    `json:"elevation_ft"`
	FrequencyKHz float64    `json:"frequency_khz"`
	RangeNM      float64    `json:"range_nm"`
	BearingOrVar float64    `json:"bearing_or_variation"`
	Terminal     string     `json:"terminal,omitempty"`
	Region       string     `json:"region,omitempty"`
}

// Airway is one published route segment between two points.
type Airway struct {
	From       string `json:"from"`
	FromRegion string `json:"from_region,omitempty"`
	To         string `json:"to"`
	ToRegion   string `json:"to_region,omitempty"`
	// Direction is N for both ways, F forward only, B backward only.
	Direction string `json:"direction,omitempty"`
	// High is true for the upper route structure.
	High   bool     `json:"high,omitempty"`
	BaseFL int      `json:"base_fl"`
	TopFL  int      `json:"top_fl"`
	Names  []string `json:"names,omitempty"`
}

// Hold is a published holding pattern.
type Hold struct {
	Ident         string  `json:"ident"`
	Region        string  `json:"region,omitempty"`
	Airport       string  `json:"airport,omitempty"`
	InboundCourse float64 `json:"inbound_course"`
	LegMinutes    float64 `json:"leg_minutes,omitempty"`
	LegNM         float64 `json:"leg_nm,omitempty"`
	// Turn is L or R. A hold turned the wrong way is a hold in somebody else's
	// airspace.
	Turn     string  `json:"turn,omitempty"`
	MinAltFt float64 `json:"min_alt_ft,omitempty"`
	MaxAltFt float64 `json:"max_alt_ft,omitempty"`
	SpeedKts float64 `json:"speed_kts,omitempty"`
}

// MinimumSafeAltitude is the published MSA around one point, in sectors.
//
// The point is named and not placed: Kind says what kind of thing Ident is, so
// it can be found — the airport itself (1), a navaid (2 and 3), or a runway
// threshold (10).
type MinimumSafeAltitude struct {
	Kind    int    `json:"kind,omitempty"`
	Ident   string `json:"ident"`
	Region  string `json:"region,omitempty"`
	Airport string `json:"airport,omitempty"`
	// Magnetic says the sector bearings are magnetic rather than true.
	Magnetic bool        `json:"magnetic,omitempty"`
	Sectors  []MSASector `json:"sectors,omitempty"`
}

// MSASector is one bearing sector's minimum altitude. The sector runs
// clockwise from FromBearingDeg to the next sector's, and the bearing is the
// one to the centre, as a chart draws it.
type MSASector struct {
	FromBearingDeg float64 `json:"from_bearing_deg"`
	RadiusNM       float64 `json:"radius_nm"`
	AltitudeFt     float64 `json:"altitude_ft"`
}

// MORACell is the grid minimum off-route altitude for one degree square.
type MORACell struct {
	LatitudeDeg  int     `json:"latitude_deg"`
	LongitudeDeg int     `json:"longitude_deg"`
	AltitudeFt   float64 `json:"altitude_ft"`
}

// AirportMeta is the per-airport row from earth_aptmeta.dat.
type AirportMeta struct {
	ICAO              string  `json:"icao"`
	Region            string  `json:"region,omitempty"`
	LatitudeDeg       float64 `json:"latitude_deg"`
	LongitudeDeg      float64 `json:"longitude_deg"`
	ElevationFt       float64 `json:"elevation_ft"`
	TransitionAltFt   float64 `json:"transition_alt_ft,omitempty"`
	TransitionLevelFt float64 `json:"transition_level_ft,omitempty"`
}

// records walks the data rows of a navigation file, skipping the byte-order and
// version headers, blank lines and the terminator.
func records(text string, visit func(fields []string)) {
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] == "99" {
			continue
		}
		// The first two lines are "I" or "A" and a version banner.
		if i < 2 {
			continue
		}
		visit(fields)
	}
}

// enroute is how the files spell "this belongs to no airport".
func enroute(value string) string {
	if strings.EqualFold(value, "ENRT") {
		return ""
	}
	return strings.ToUpper(value)
}

func ParseFixes(text string) []Fix {
	var out []Fix
	records(text, func(f []string) {
		if len(f) < 5 {
			return
		}
		out = append(out, Fix{
			Ident: f[2], LatitudeDeg: number(f[0]), LongitudeDeg: number(f[1]),
			Terminal: enroute(f[3]), Region: strings.ToUpper(field(f, 4)),
		})
	})
	return out
}

func ParseNavaids(text string) []Navaid {
	var out []Navaid
	records(text, func(f []string) {
		if len(f) < 10 {
			return
		}
		out = append(out, Navaid{
			Kind: NavaidKind(atoi(f[0])), LatitudeDeg: number(f[1]), LongitudeDeg: number(f[2]),
			ElevationFt: number(f[3]), FrequencyKHz: number(f[4]), RangeNM: number(f[5]),
			BearingOrVar: number(f[6]), Ident: strings.ToUpper(f[7]),
			Terminal: enroute(f[8]), Region: strings.ToUpper(field(f, 9)),
			Name: strings.Join(f[min(10, len(f)):], " "),
		})
	})
	return out
}

func ParseAirways(text string) []Airway {
	var out []Airway
	records(text, func(f []string) {
		if len(f) < 11 {
			return
		}
		out = append(out, Airway{
			From: strings.ToUpper(f[0]), FromRegion: strings.ToUpper(f[1]),
			To: strings.ToUpper(f[3]), ToRegion: strings.ToUpper(f[4]),
			Direction: strings.ToUpper(f[6]), High: atoi(f[7]) == 2,
			BaseFL: atoi(f[8]), TopFL: atoi(f[9]),
			// One segment can belong to several published airways.
			Names: strings.Split(f[10], "-"),
		})
	})
	return out
}

func ParseHolds(text string) []Hold {
	var out []Hold
	records(text, func(f []string) {
		if len(f) < 11 {
			return
		}
		out = append(out, Hold{
			Ident: strings.ToUpper(f[0]), Region: strings.ToUpper(f[1]),
			Airport: enroute(f[2]), InboundCourse: number(f[4]),
			LegMinutes: number(f[5]), LegNM: number(f[6]),
			Turn: strings.ToUpper(f[7]), MinAltFt: number(f[8]),
			MaxAltFt: number(f[9]), SpeedKts: number(f[10]),
		})
	})
	return out
}

// ParseMSA reads earth_msa.dat. Each row names its centre, says whether its
// bearings are magnetic, and lists sectors as bearing, altitude in hundreds of
// feet and radius in miles until a zero row.
//
// Altitude comes before radius. It was read the other way round, and Ottawa's
// one sector — "180 029 25", 2,900 feet out to 25 miles — read as 2,500 feet
// out to 29; Bou Saada's 8,600 feet read as 2,500. Every radius in the file is
// 25 or 30 and nothing about the altitudes is, which is how the order shows.
func ParseMSA(text string) []MinimumSafeAltitude {
	var out []MinimumSafeAltitude
	records(text, func(f []string) {
		if len(f) < 5 {
			return
		}
		kind, _ := strconv.Atoi(f[0])
		msa := MinimumSafeAltitude{
			Kind: kind, Ident: strings.ToUpper(f[1]), Region: strings.ToUpper(f[2]),
			Airport: enroute(f[3]), Magnetic: strings.EqualFold(f[4], "M"),
		}
		for i := 5; i+2 < len(f); i += 3 {
			bearing, altitude, radius := number(f[i]), number(f[i+1]), number(f[i+2])
			if radius == 0 || altitude == 0 {
				break
			}
			msa.Sectors = append(msa.Sectors, MSASector{
				FromBearingDeg: bearing, RadiusNM: radius, AltitudeFt: altitude * 100,
			})
		}
		if len(msa.Sectors) > 0 {
			out = append(out, msa)
		}
	})
	return out
}

// ParseMORA reads the grid of minimum off-route altitudes. Each row starts at a
// latitude and longitude and gives one value per degree of longitude east.
func ParseMORA(text string) []MORACell {
	var out []MORACell
	records(text, func(f []string) {
		if len(f) < 3 {
			return
		}
		latitude, longitude := atoi(strings.TrimPrefix(f[0], "+")), atoi(strings.TrimPrefix(f[1], "+"))
		if strings.HasPrefix(f[0], "-") {
			latitude = atoi(f[0])
		}
		if strings.HasPrefix(f[1], "-") {
			longitude = atoi(f[1])
		}
		for i, value := range f[2:] {
			if strings.EqualFold(value, "UNK") {
				continue
			}
			out = append(out, MORACell{
				LatitudeDeg: latitude, LongitudeDeg: longitude + i,
				AltitudeFt: number(value) * 100,
			})
		}
	})
	return out
}

func ParseAirportMeta(text string) []AirportMeta {
	var out []AirportMeta
	records(text, func(f []string) {
		if len(f) < 5 {
			return
		}
		meta := AirportMeta{
			ICAO: strings.ToUpper(f[0]), Region: strings.ToUpper(f[1]),
			LatitudeDeg: number(f[2]), LongitudeDeg: number(f[3]), ElevationFt: number(f[4]),
		}
		if len(f) >= 9 {
			meta.TransitionAltFt = number(f[8])
		}
		if len(f) >= 10 {
			// Written as a flight level, "FL180".
			meta.TransitionLevelFt = number(strings.TrimPrefix(strings.ToUpper(f[9]), "FL")) * 100
		}
		out = append(out, meta)
	})
	return out
}
