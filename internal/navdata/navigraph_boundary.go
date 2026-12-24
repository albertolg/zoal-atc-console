package navdata

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The flight information regions from the Navigraph export: the published
// lines one area control centre's sky ends at and the next one's begins.
//
// atc.dat already draws the domestic centres along these lines, to the same
// points. What it does not have is two things. The oceanic areas are in no
// file at all, so this console drew them as rectangles; the export has the
// published outlines. And a handful of regions have no centre in atc.dat —
// Gander Domestic, which is Newfoundland and Labrador, is one — so an aircraft
// there belonged to nobody.
type navigraphBoundary struct {
	Type      string
	Name      string
	FloorFt   float64
	CeilingFt float64
	Hz        contract.FrequencyHz
	Outlet    string
	Points    []Point
}

// ReadNavigraphRegions reads every FIR and UIR outline.
func ReadNavigraphRegions(ctx context.Context, path string) ([]navigraphBoundary, error) {
	db, err := openNavigraph(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT type, COALESCE(name, ''), COALESCE(min_altitude, 0), COALESCE(max_altitude, 0),
		       COALESCE(com_frequency, 0), COALESCE(com_name, ''), geometry
		FROM boundary WHERE type IN ('FIR', 'UIR') ORDER BY boundary_id`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read regions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []navigraphBoundary
	for rows.Next() {
		var region navigraphBoundary
		var kHz int64
		var geometry []byte
		if err := rows.Scan(&region.Type, &region.Name, &region.FloorFt, &region.CeilingFt,
			&kHz, &region.Outlet, &geometry); err != nil {
			return nil, fmt.Errorf("navdata: read regions: %w", err)
		}
		region.Name = strings.ToUpper(strings.TrimSpace(region.Name))
		if kHz >= 118000 && kHz <= 137000 {
			region.Hz = contract.FrequencyHz(kHz * 1000)
		}
		region.Points = decodeRing(geometry)
		if region.Name == "" || region.Name == "NO FIR" || len(region.Points) < 3 {
			continue
		}
		out = append(out, region)
	}
	return out, rows.Err()
}

// decodeRing reads the export's line geometry: a big-endian count, then that
// many longitude and latitude pairs as big-endian float32.
func decodeRing(blob []byte) []Point {
	if len(blob) < 4 {
		return nil
	}
	count := int(binary.BigEndian.Uint32(blob))
	if count <= 0 || len(blob) < 4+8*count {
		return nil
	}
	points := make([]Point, 0, count)
	for i := range count {
		offset := 4 + 8*i
		longitude := float64(math.Float32frombits(binary.BigEndian.Uint32(blob[offset:])))
		latitude := float64(math.Float32frombits(binary.BigEndian.Uint32(blob[offset+4:])))
		if math.IsNaN(latitude) || math.IsNaN(longitude) || math.Abs(latitude) > 90 || math.Abs(longitude) > 180 {
			return nil
		}
		points = append(points, Point{LatitudeDeg: latitude, LongitudeDeg: longitude})
	}
	return points
}

func (r *navigraphBoundary) volume() Volume {
	volume := Volume{FloorFt: r.FloorFt, CeilingFt: r.CeilingFt, Points: r.Points}
	volume.measure()
	return volume
}

// regionName is a region's name as a centre is called: Gander Domestic is
// Gander Center.
func regionName(name string) string {
	name = strings.TrimSuffix(name, " DOMESTIC")
	words := strings.Fields(strings.ToLower(name))
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

// applyRegions draws the oceanic areas on their published outlines and adds
// a centre for every region with a published frequency and no centre of its
// own. It returns how many of each it did.
func applyRegions(facilities []Facility, regions []navigraphBoundary) ([]Facility, int, int) {
	byName := map[string][]navigraphBoundary{}
	for _, region := range regions {
		byName[region.Name] = append(byName[region.Name], region)
	}
	outlined := 0
	centres := map[string]bool{}
	for i := range facilities {
		facility := &facilities[i]
		name := strings.ToUpper(facility.Name)
		if facility.Role == contract.RoleCenter {
			centres[name] = true
			centres[name+" DOMESTIC"] = true
		}
		if facility.Role != contract.RoleOceanic {
			continue
		}
		published := byName[name]
		if len(published) == 0 {
			// Reykjavik publishes one region for its domestic and oceanic sky.
			published = byName[strings.TrimSuffix(name, " OCEANIC")]
		}
		if len(published) == 0 {
			continue
		}
		facility.Airspace = facility.Airspace[:0:0]
		for _, region := range published {
			facility.Airspace = append(facility.Airspace, region.volume())
		}
		outlined++
		centres[name] = true
	}

	added := 0
	seen := map[string]int{}
	for _, region := range regions {
		if region.Hz == 0 || centres[region.Name] || strings.Contains(region.Name, "OCEANIC") {
			continue
		}
		if _, found := seen[region.Name]; !found && coveredByCentre(facilities, region) {
			// atc.dat names regions its own way — Gander Centre is filed as
			// GANDER OCEANIC, with sixty domestic channels over Newfoundland —
			// so a region is somebody's whenever a centre already works the
			// middle of it, whatever it is called.
			continue
		}
		if index, found := seen[region.Name]; found {
			// The UIR over a FIR of the same name is the same centre higher up.
			facilities[index].Airspace = append(facilities[index].Airspace, region.volume())
			if !containsHz(facilities[index].Frequencies, region.Hz) {
				facilities[index].Frequencies = append(facilities[index].Frequencies, region.Hz)
			}
			continue
		}
		facilities = append(facilities, Facility{
			Name: regionName(region.Name), Role: contract.RoleCenter, Published: "ctr",
			Frequencies: []contract.FrequencyHz{region.Hz},
			Airspace:    []Volume{region.volume()},
		})
		seen[region.Name] = len(facilities) - 1
		added++
	}
	return facilities, outlined, added
}

// coveredByCentre reports whether an enroute facility already works the
// middle of a region.
func coveredByCentre(facilities []Facility, region navigraphBoundary) bool {
	latitude, longitude := centroid(region.Points)
	altitude := (region.FloorFt + min(region.CeilingFt, 45000)) / 2
	for _, facility := range facilities {
		if facility.Role != contract.RoleCenter && facility.Role != contract.RoleOceanic {
			continue
		}
		for _, volume := range facility.Airspace {
			if volume.Contains(latitude, longitude, altitude) {
				return true
			}
		}
	}
	return false
}

// centroid is the mean of a ring's points, with longitudes unwrapped across
// the date line so a region straddling it is not centred on the far side of
// the planet.
func centroid(points []Point) (float64, float64) {
	if len(points) == 0 {
		return 0, 0
	}
	latitude, longitude := 0.0, 0.0
	base := points[0].LongitudeDeg
	for _, point := range points {
		lon := point.LongitudeDeg
		for lon-base > 180 {
			lon -= 360
		}
		for lon-base < -180 {
			lon += 360
		}
		latitude += point.LatitudeDeg
		longitude += lon
	}
	n := float64(len(points))
	longitude = math.Mod(longitude/n+540, 360) - 180
	return latitude / n, longitude
}

func containsHz(list []contract.FrequencyHz, hz contract.FrequencyHz) bool {
	return slices.Contains(list, hz)
}
