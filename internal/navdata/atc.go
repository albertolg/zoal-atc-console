package navdata

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Facility is one controller X-Plane describes in atc.dat, with the airspace
// it owns.
//
// This is where enroute control comes from. apt.dat publishes frequencies at an
// airport and says nothing about who works the sky between airports; atc.dat
// names the centre and terminal controllers and draws their boundaries, which
// is what lets a console decide who an aircraft nowhere near an airport is
// talking to.
type Facility struct {
	Name       string        `json:"name"`
	FacilityID string        `json:"facility_id,omitempty"`
	ICAO       string        `json:"icao,omitempty"`
	Role       contract.Role `json:"role"`
	// Country is the state this facility belongs to, as an ISO 3166-1 alpha-3
	// code: the one most of the airports under it publish, or the built-in
	// table's for an oceanic area (country.go). Empty where nothing says.
	Country string `json:"country,omitempty"`
	// Published is the atc.dat role token, kept because "tracon" and "ctr" are
	// how an operator would recognise the position.
	Published       string                 `json:"published"`
	Class           string                 `json:"class,omitempty"`
	TransitionAltFt float64                `json:"transition_alt_ft,omitempty"`
	Frequencies     []contract.FrequencyHz `json:"frequencies,omitempty"`
	// ClaimedElsewhere are the channels in that list which an airport inside
	// this facility's own airspace publishes under a name identifying a
	// different position. They are somebody else's, and `Channel` skips them.
	//
	// The enroute file lists a centre's channels and names none of them, so
	// this is the only published evidence about which of twenty-eight belongs
	// to the centre and which to a terminal position under it.
	ClaimedElsewhere []contract.FrequencyHz `json:"claimed_elsewhere,omitempty"`
	// ClaimedBy is the airport that claimed each of those channels, so a call
	// on one reaches that airport's position rather than this facility.
	ClaimedBy map[contract.FrequencyHz]string `json:"claimed_by,omitempty"`
	// Broadcast are the channels in that list which a field under this
	// facility's boundary publishes as a recorded broadcast — ATIS, AWOS,
	// ASOS. Nobody works them, so a call on one still reaches this facility,
	// but `Channel` does not send a pilot there: the simulator plays the
	// field's broadcast on it. Minneapolis Center lists 118.05, which
	// Roscommon's ASOS is on, and above FL180 told every aircraft over
	// northern Michigan to call it.
	Broadcast []contract.FrequencyHz `json:"broadcast,omitempty"`
	// Sectors are the fields under a centre that publish one of its channels
	// as the centre to call there. Each channel among them is a sector
	// position of its own, working the sky nearest its fields (sector.go).
	Sectors  []SectorField `json:"sectors,omitempty"`
	Airspace []Volume      `json:"airspace,omitempty"`
	// extent bounds every volume, worked out when the dataset is loaded.
	extent *boundry
}

// Volume is one piece of airspace: a polygon with a floor and a ceiling.
type Volume struct {
	FloorFt   float64 `json:"floor_ft"`
	CeilingFt float64 `json:"ceiling_ft"`
	Points    []Point `json:"points"`
	bounds    *boundry
}

// Point is one vertex of an airspace boundary.
type Point struct {
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
}

type boundry struct {
	minLat, maxLat, minLon, maxLon float64
	// wraps is the boundary crossing the 180th meridian (Volume.wraps).
	wraps bool
}

// indexVolumes works out every volume's bounds once, when the navigation
// chunk is loaded so coverage checks can skip volumes without scanning
// their points.
func indexVolumes(facilities []Facility) {
	for i := range facilities {
		var extent *boundry
		for j := range facilities[i].Airspace {
			volume := &facilities[i].Airspace[j]
			volume.measure()
			box := *volume.bounds
			if box.wraps {
				// A boundary across the date line is tested in its own
				// longitudes; the facility's extent cannot hold it.
				extent = nil
				break
			}
			if extent == nil {
				first := box
				extent = &first
				continue
			}
			extent.minLat, extent.maxLat = min(extent.minLat, box.minLat), max(extent.maxLat, box.maxLat)
			extent.minLon, extent.maxLon = min(extent.minLon, box.minLon), max(extent.maxLon, box.maxLon)
		}
		facilities[i].extent = extent
	}
}

// outside reports a point clear of every volume a facility owns, from the
// extent indexVolumes worked out. A facility without one is never ruled out
// here.
func (f *Facility) outside(latitude, longitude float64) bool {
	e := f.extent
	return e != nil && (latitude < e.minLat || latitude > e.maxLat || longitude < e.minLon || longitude > e.maxLon)
}

// atcRoles maps what atc.dat calls a position to the controller that works it.
// A TRACON is the approach and departure control for a terminal area.
var atcRoles = map[string]contract.Role{
	"twr":    contract.RoleTower,
	"tracon": contract.RoleApproach,
	"ctr":    contract.RoleCenter,
}

// ParseFacilities reads the controller records out of atc.dat.
func ParseFacilities(text string) []Facility {
	var facilities []Facility
	var current *Facility
	var volume *Volume

	for line := range strings.SplitSeq(text, "\n") {
		fields := strings.Fields(strings.TrimRight(line, "\r"))
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "CONTROLLER":
			current = &Facility{}
		case "CONTROLLER_END":
			if current != nil && current.Role != "" {
				facilities = append(facilities, *current)
			}
			current, volume = nil, nil
		}
		if current == nil {
			continue
		}
		switch fields[0] {
		case "NAME":
			current.Name = strings.Join(fields[1:], " ")
		case "FACILITY_ID":
			current.FacilityID = field(fields, 1)
		case "ICAO":
			current.ICAO = strings.ToUpper(field(fields, 1))
		case "ROLE":
			current.Published = strings.ToLower(field(fields, 1))
			// A role this console does not host leaves Role empty, and the
			// record is dropped rather than guessed at.
			current.Role = atcRoles[current.Published]
		case "CLASS":
			current.Class = field(fields, 1)
		case "TRANSITION_ALT":
			current.TransitionAltFt = number(field(fields, 1))
		case "FREQ":
			if raw := number(field(fields, 1)); raw > 0 {
				current.Frequencies = append(current.Frequencies, tenKilohertz(raw))
			}
		case "AIRSPACE_POLYGON_BEGIN":
			volume = &Volume{
				FloorFt: number(field(fields, 1)), CeilingFt: number(field(fields, 2)),
			}
		case "AIRSPACE_POLYGON_END":
			if volume != nil && len(volume.Points) >= 3 {
				volume.measure()
				current.Airspace = append(current.Airspace, *volume)
			}
			volume = nil
		case "POINT":
			if volume != nil && len(fields) >= 3 {
				volume.Points = append(volume.Points, Point{
					LatitudeDeg: number(fields[1]), LongitudeDeg: number(fields[2]),
				})
			}
		}
	}
	return facilities
}

// Contains reports whether a position is inside this volume.
//
// The altitude test comes first and is cheap, then a bounding box, then the
// crossing count. Airspace is checked for every aircraft on every turn and a
// centre boundary can carry a few hundred vertices.
//
// A boundary drawn across the 180th meridian is tested in longitudes that run
// on past it. Oakland Oceanic is published from 179.99999 east to 179.99999
// west, and read as plain longitudes its edge back across the date line spans
// the whole planet the other way: the box covered every longitude and the
// crossing count put Ottawa inside it. Only the smallest-volume rule hid that,
// so anywhere no real centre was drawn the console answered "Oakland Oceanic".
//
// A floor is published as the foot above the limit it sits on: Vancouver's
// shelves begin at 2,501 and 9,501 because they are "above 2,500" and "above
// 9,500", and the tower's zone under them ends at 2,500. Read exactly, the foot
// between belongs to nobody but the centre, and on 30 November a position
// report at 2,500.25 feet put ACA252 in it: Vancouver Departure handed the
// aircraft to Center at 3,000 feet off the runway. A floor counts from the foot
// below it, as TerminalArea already stacks volumes.
func (v *Volume) Contains(latitude, longitude, altitudeFt float64) bool {
	if altitudeFt < v.FloorFt-publishedFloorFt || (v.CeilingFt > 0 && altitudeFt > v.CeilingFt) {
		return false
	}
	return v.over(latitude, longitude)
}

// over reports whether a point lies inside this volume's boundary, at
// whatever level.
func (v *Volume) over(latitude, longitude float64) bool {
	if len(v.Points) < 3 {
		return false
	}
	box := v.box()
	wraps := box.wraps
	longitude = unwrapped(longitude, wraps)
	if latitude < box.minLat || latitude > box.maxLat ||
		longitude < box.minLon || longitude > box.maxLon {
		return false
	}
	inside := false
	for i, j := 0, len(v.Points)-1; i < len(v.Points); j, i = i, i+1 {
		first, second := v.Points[i], v.Points[j]
		if (first.LatitudeDeg > latitude) == (second.LatitudeDeg > latitude) {
			continue
		}
		firstLon := unwrapped(first.LongitudeDeg, wraps)
		secondLon := unwrapped(second.LongitudeDeg, wraps)
		at := (secondLon-firstLon)*(latitude-first.LatitudeDeg)/
			(second.LatitudeDeg-first.LatitudeDeg) + firstLon
		if longitude < at {
			inside = !inside
		}
	}
	return inside
}

// wraps reports a boundary drawn across the 180th meridian: one with an edge
// more than half the planet wide, which no published airspace has, so the edge
// is the short way across the date line.
func (v *Volume) wraps() bool {
	for i, j := 0, len(v.Points)-1; i < len(v.Points); j, i = i, i+1 {
		if math.Abs(v.Points[i].LongitudeDeg-v.Points[j].LongitudeDeg) > 180 {
			return true
		}
	}
	return false
}

// unwrapped is a longitude in the 0 to 360 range a boundary across the date
// line is tested in, and unchanged for every other boundary.
func unwrapped(longitude float64, wraps bool) float64 {
	if wraps && longitude < 0 {
		return longitude + 360
	}
	return longitude
}

// measure works out the box once, for a volume whose boundary is complete. A
// build asks every volume about every field in the world, and working the box
// out again for each question was most of the two minutes a build took.
func (v *Volume) measure() {
	v.bounds = nil
	box := v.box()
	v.bounds = &box
}

func (v *Volume) box() boundry {
	if v.bounds != nil {
		return *v.bounds
	}
	wraps := v.wraps()
	box := boundry{minLat: 90, maxLat: -90, minLon: 360, maxLon: -180, wraps: wraps}
	for _, point := range v.Points {
		longitude := unwrapped(point.LongitudeDeg, wraps)
		box.minLat = min(box.minLat, point.LatitudeDeg)
		box.maxLat = max(box.maxLat, point.LatitudeDeg)
		box.minLon = min(box.minLon, longitude)
		box.maxLon = max(box.maxLon, longitude)
	}
	return box
}

// Covers reports whether this facility owns the airspace a position is in.
func (f *Facility) Covers(latitude, longitude, altitudeFt float64) bool {
	if f.outside(latitude, longitude) {
		return false
	}
	for _, volume := range f.Airspace {
		if volume.Contains(latitude, longitude, altitudeFt) {
			return true
		}
	}
	return false
}

// Over reports whether a point lies under this facility's boundary, at any
// of its levels.
//
// It is the question asked about a field, which is on the ground: whether
// what the field publishes is evidence about this facility's channels. A
// centre atc.dat files in two blocks, the surface to FL180 and FL180 up, is
// over the same fields in both, and asked at the surface the upper block was
// over none of them. Every channel it lists was then its own: Minneapolis
// Center's above FL180 was 118.05, which Aitkin publishes as Minneapolis
// Approach.
func (f *Facility) Over(latitude, longitude float64) bool {
	if f.outside(latitude, longitude) {
		return false
	}
	for _, volume := range f.Airspace {
		if volume.over(latitude, longitude) {
			return true
		}
	}
	return false
}

// footprint is a rough size of the airspace a facility owns, used only to
// prefer the smaller of two that both contain an aircraft.
func (f *Facility) footprint() float64 {
	total := 0.0
	for _, volume := range f.Airspace {
		box := volume.box()
		total += (box.maxLat - box.minLat) * (box.maxLon - box.minLon)
	}
	return total
}

// Works reports whether this facility is published on a channel.
func (f *Facility) Works(channel contract.FrequencyHz) bool {
	return slices.Contains(f.Frequencies, channel)
}

// ID is the station identifier an operator would recognise.
func (f *Facility) ID() string {
	name := f.FacilityID
	if name == "" {
		name = f.ICAO
	}
	if name == "" {
		name = strings.ReplaceAll(strings.ToUpper(f.Name), " ", "_")
	}
	return name + "_" + strings.ToUpper(shortRole(f.Role))
}

func atoi(value string) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0
	}
	return parsed
}

// tenKilohertz reads a frequency written in units of ten kilohertz, the way
// atc.dat and the older apt.dat rows write them: 12045 is 120.450 MHz.
//
// Ten kilohertz cannot say the last digit of a 25 kHz channel, so X-Plane
// writes 124.025 as 12402 and 124.075 as 12407: a value ending in 2 or 7 is
// five kilohertz higher than it reads. Taken literally, Toronto Centre was
// sent as "one two four point zero two" — a channel no radio can tune — and a
// pilot who tuned the real 124.025 would not have matched it.
func tenKilohertz(raw float64) contract.FrequencyHz {
	units := int64(math.Round(raw))
	hz := contract.FrequencyHz(units * 10_000)
	if digit := units % 10; digit == 2 || digit == 7 {
		hz += 5_000
	}
	return hz
}

// publishedFloorFt is the foot a published floor sits above the limit it is
// "above": 2,501 for a shelf over a zone that ends at 2,500.
const publishedFloorFt = 1
