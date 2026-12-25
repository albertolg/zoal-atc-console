package navdata

import (
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The published airspace file.
//
// atc.dat says which controller works a position and on what frequency, and
// draws a boundary for each one, but it draws no terminal area at a field with
// no TRACON in the simulator's data. There the only volumes are the tower's
// control zone and the centre's, and a departure controller would own no sky.
// The airspace file publishes the terminal area; which of the volumes over a
// field it is, terminal_area.go decides.
//
// This file reads geometry only. Which role works a volume and on what channel
// comes from the published frequency's own name.

// ControlledAirspace is one published volume: a class, a name, a floor, a
// ceiling and the polygon it encloses.
type ControlledAirspace struct {
	// Class is the OpenAir class token as published: "C", "B", "D", "CTR",
	// "A", and the special-use classes this console does not control in.
	Class string `json:"class"`
	// Name is the airspace's published name, which is the field or area it
	// belongs to rather than a controller: "OTTAWA", "AALBORG CTR",
	// "ABIDJAN TMA SECTOR A".
	Name      string  `json:"name"`
	FloorFt   float64 `json:"floor_ft"`
	CeilingFt float64 `json:"ceiling_ft"`
	Points    []Point `json:"points,omitempty"`
	bounds    *boundry
}

// ParseControlledAirspace reads the OpenAir airspace file.
//
// The shipped file uses a narrow dialect and the parser reads only that: every
// volume is AC/AN/AL/AH followed by DP vertices, with no arcs, circles or
// variables, and every altitude is either GND or a figure in feet MSL. An
// unknown directive is skipped rather than guessed at, and a volume missing a
// class, a name or either limit is dropped.
func ParseControlledAirspace(text string) []ControlledAirspace {
	var out []ControlledAirspace
	var current *ControlledAirspace
	floorSaid, ceilingSaid := false, false

	finish := func() {
		if current == nil {
			return
		}
		if current.Class != "" && current.Name != "" &&
			floorSaid && ceilingSaid && len(current.Points) >= 3 {
			measured := current.volume()
			measured.measure()
			current.bounds = measured.bounds
			out = append(out, *current)
		}
		current, floorSaid, ceilingSaid = nil, false, false
	}

	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if len(line) < 3 {
			continue
		}
		directive, value := line[:2], strings.TrimSpace(line[2:])
		switch directive {
		case "AC":
			// A class begins a volume, so it also ends the one before it,
			// whether or not the blank line that separates them is there.
			finish()
			current = &ControlledAirspace{Class: strings.ToUpper(value)}
		case "AN":
			if current != nil {
				current.Name = value
			}
		case "AL":
			if current != nil {
				current.FloorFt, floorSaid = openAirAltitude(value)
			}
		case "AH":
			if current != nil {
				current.CeilingFt, ceilingSaid = openAirAltitude(value)
			}
		case "DP":
			if current == nil {
				continue
			}
			if point, ok := openAirPoint(value); ok {
				current.Points = append(current.Points, point)
			}
		}
	}
	finish()
	return out
}

// openAirAltitude reads a limit in the two forms the file uses: the surface,
// and a figure in feet above mean sea level.
//
// A form this does not recognise returns false rather than zero, because zero
// is a real altitude: several volumes have a floor of "0 MSL".
func openAirAltitude(value string) (float64, bool) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "GND" || value == "SFC" {
		return 0, true
	}
	fields := strings.Fields(value)
	if len(fields) != 2 || fields[1] != "MSL" {
		return 0, false
	}
	feet, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return feet, true
}

// openAirPoint reads a vertex, published as degrees, minutes and seconds with
// the hemisphere named rather than signed: "45:26:09 N 075:42:29 W".
func openAirPoint(value string) (Point, bool) {
	fields := strings.Fields(value)
	if len(fields) != 4 {
		return Point{}, false
	}
	latitude, ok := sexagesimal(fields[0], fields[1], "N", "S")
	if !ok {
		return Point{}, false
	}
	longitude, ok := sexagesimal(fields[2], fields[3], "E", "W")
	if !ok {
		return Point{}, false
	}
	if latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 {
		return Point{}, false
	}
	return Point{LatitudeDeg: latitude, LongitudeDeg: longitude}, true
}

// sexagesimal converts "075:42:29" plus "W" into a signed decimal degree.
func sexagesimal(figure, hemisphere, positive, negative string) (float64, bool) {
	parts := strings.Split(figure, ":")
	if len(parts) != 3 {
		return 0, false
	}
	degrees, err := strconv.ParseFloat(parts[0], 64)
	if err != nil || degrees < 0 {
		return 0, false
	}
	minutes, err := strconv.ParseFloat(parts[1], 64)
	if err != nil || minutes < 0 || minutes >= 60 {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(parts[2], 64)
	if err != nil || seconds < 0 || seconds >= 60 {
		return 0, false
	}
	decimal := degrees + minutes/60 + seconds/3600
	switch strings.ToUpper(strings.TrimSpace(hemisphere)) {
	case positive:
		return decimal, true
	case negative:
		return -decimal, true
	}
	return 0, false
}

// controlZone reports the surface airspace around a field, which the tower
// works and atc.dat already draws.
func (a *ControlledAirspace) controlZone() bool { return a.Class == "CTR" }

// controlled reports a class an IFR aircraft is worked in. The special-use
// classes (restricted, prohibited, danger, alert) are published in the same
// file and are not anybody's terminal area.
func (a *ControlledAirspace) controlled() bool {
	switch a.Class {
	case "A", "B", "C", "D", "E":
		return true
	}
	return false
}

func (a *ControlledAirspace) encloses(latitude, longitude float64) bool {
	volume := a.volume()
	return volume.Contains(latitude, longitude, (a.FloorFt+a.CeilingFt)/2)
}

func (a *ControlledAirspace) volume() Volume {
	return Volume{FloorFt: a.FloorFt, CeilingFt: a.CeilingFt, Points: a.Points, bounds: a.bounds}
}

// reachNM is how far the farthest point of a volume lies from a field.
func (a *ControlledAirspace) reachNM(latitude, longitude float64) float64 {
	far := 0.0
	for _, point := range a.Points {
		centre := geo.At(latitude, longitude)
		far = math.Max(far, centre.DistanceNM(geo.At(point.LatitudeDeg, point.LongitudeDeg)))
	}
	return far
}

// middle is the average of a volume's vertices.
func (a *ControlledAirspace) middle() Point {
	var latitude, longitude float64
	for _, point := range a.Points {
		latitude += point.LatitudeDeg
		longitude += point.LongitudeDeg
	}
	count := float64(len(a.Points))
	return Point{LatitudeDeg: latitude / count, LongitudeDeg: longitude / count}
}
