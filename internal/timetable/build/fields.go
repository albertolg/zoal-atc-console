package build

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

const (
	glideFtPerNM = 318.0 // a 3 degree path
	// An aircraft on final flies the runway's course within finalTrackDeg and
	// is within finalHeightFt of the path: pressure altitude, uncorrected, is
	// off by hundreds of feet.
	finalTrackDeg = 20.0
	finalHeightFt = 600.0
	// finalNM reaches past the threshold of the longest runway from 1,500 feet
	// up the path, which is 4.6 NM out.
	finalNM = 8.0
)

// field is an airport a flight can leave from or land at.
type field struct {
	icao        string
	at          geo.Point
	elevationFt float64
	finals      []final
}

// final is a runway end as an arrival lines up with it: its threshold, and the
// way along the runway from there, in NM east and north.
type final struct {
	navdata.Threshold
	east, north, length, course float64
}

// fieldIndex answers which field an aircraft is at, by one-degree cell.
type fieldIndex struct {
	cells     map[[2]int][]*field
	highestFt float64
}

// loadFields reads every field the installation publishes procedures for.
func loadFields(layout *navdata.Layout) (*fieldIndex, error) {
	var fields []*field
	for _, source := range layout.Of(navdata.KindProcedures) {
		text, err := os.ReadFile(source.Path)
		if err != nil {
			return nil, err
		}
		if f := newField(source.Label, navdata.ParseThresholds(string(text))); f != nil {
			fields = append(fields, f)
		}
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("%s publishes no airport's runways (CIFP)", layout.Root)
	}
	return indexFields(fields), nil
}

// newField is a field at the middle of its runway ends, as high as the
// highest. Nil without a runway.
func newField(icao string, ends []navdata.Threshold) *field {
	if len(ends) == 0 {
		return nil
	}
	f := &field{icao: icao, elevationFt: math.Inf(-1)}
	for _, end := range ends {
		f.at.LatitudeDeg += end.LatitudeDeg / float64(len(ends))
		f.at.LongitudeDeg += end.LongitudeDeg / float64(len(ends))
		f.elevationFt = max(f.elevationFt, end.ElevationFt)
	}
	k := math.Cos(f.at.LatitudeDeg * math.Pi / 180)
	for _, end := range ends {
		for _, other := range ends {
			if other.Ident != reciprocal(end.Ident) {
				continue
			}
			east := (other.LongitudeDeg - end.LongitudeDeg) * k * 60
			north := (other.LatitudeDeg - end.LatitudeDeg) * 60
			if length := math.Hypot(east, north); length >= 0.2 {
				f.finals = append(f.finals, final{end, east, north, length, math.Atan2(east, north) * 180 / math.Pi})
			}
			break
		}
	}
	return f
}

func indexFields(fields []*field) *fieldIndex {
	x := &fieldIndex{cells: map[[2]int][]*field{}}
	for _, f := range fields {
		cell := degreeCell(f.at.LatitudeDeg, f.at.LongitudeDeg)
		x.cells[cell] = append(x.cells[cell], f)
		x.highestFt = max(x.highestFt, f.elevationFt)
	}
	return x
}

func degreeCell(lat, lon float64) [2]int {
	return [2]int{int(math.Floor(lat)), int(math.Floor(lon))}
}

type nearField struct {
	*field
	nm float64
}

// near is every field within nm, nearest first. nm is well under a degree of
// longitude anywhere an airliner goes, so the neighbouring cells reach it.
func (x *fieldIndex) near(lat, lon, nm float64) []nearField {
	var out []nearField
	here, cell := geo.At(lat, lon), degreeCell(lat, lon)
	for i := cell[0] - 1; i <= cell[0]+1; i++ {
		for j := cell[1] - 1; j <= cell[1]+1; j++ {
			for _, f := range x.cells[[2]int{i, j}] {
				if math.Abs(f.at.LatitudeDeg-lat)*60 > nm {
					continue
				}
				if d := here.DistanceNM(f.at); d <= nm {
					out = append(out, nearField{f, d})
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b nearField) int {
		if a.nm != b.nm {
			if a.nm < b.nm {
				return -1
			}
			return 1
		}
		return strings.Compare(a.icao, b.icao)
	})
	return out
}

// at is the field an aircraft is at: the nearest it is on the ground by, or is
// low over.
func (x *fieldIndex) at(s *sample) *field {
	if !s.onGround && (!s.altFt.ok || s.altFt.v-x.highestFt > lowAGLFt) {
		return nil // most of a trace is cruise, above every field there is
	}
	for _, f := range x.near(s.lat, s.lon, nearNM) {
		if s.onGround || s.altFt.v-f.elevationFt <= lowAGLFt {
			return f.field
		}
	}
	return nil
}

// onFinal is the field an aircraft is low on final to, by the runway it is
// lined up with. The nearest field is the wrong answer for an arrival: three
// miles out of Newark the nearest is Linden.
func (x *fieldIndex) onFinal(s *sample) *field {
	if !s.altFt.ok || !s.trackDeg.ok || s.altFt.v-x.highestFt > lowAGLFt {
		return nil
	}
	var best *field
	least := math.Inf(1)
	for _, f := range x.near(s.lat, s.lon, finalNM) {
		if s.altFt.v-f.elevationFt > lowAGLFt {
			continue
		}
		if misfit := f.finalMisfit(s); misfit < least {
			best, least = f.field, misfit
		}
	}
	return best
}

// finalMisfit is how far off the best of the field's finals an aircraft is: 0
// on one exactly, and infinite on none.
func (f *field) finalMisfit(s *sample) float64 {
	k := math.Cos(f.at.LatitudeDeg * math.Pi / 180)
	best := math.Inf(1)
	for _, end := range f.finals {
		if turn(s.trackDeg.v, end.course) > finalTrackDeg {
			continue
		}
		px, py := (s.lon-end.LongitudeDeg)*k*60, (s.lat-end.LatitudeDeg)*60
		toGo := -(px*end.east + py*end.north) / end.length // to the threshold; negative past it
		aside := math.Abs(px*end.north-py*end.east) / end.length
		if toGo < -end.length || aside > 0.3+0.03*max(toGo, 0) {
			continue
		}
		offPath := math.Abs(s.altFt.v - end.ElevationFt - 50 - glideFtPerNM*max(toGo, 0))
		if offPath > finalHeightFt {
			continue
		}
		best = min(best, aside/0.3+offPath/300)
	}
	return best
}

// reciprocal is the other end of a runway: 34R for 16L.
func reciprocal(ident string) string {
	number, err := strconv.Atoi(strings.TrimRight(ident, "LRC"))
	if err != nil {
		return ""
	}
	side := strings.TrimLeft(ident, "0123456789")
	switch side {
	case "L":
		side = "R"
	case "R":
		side = "L"
	}
	return fmt.Sprintf("%02d%s", (number+17)%36+1, side)
}

// turn is the angle between two headings, 0 to 180.
func turn(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	return min(d, 360-d)
}
