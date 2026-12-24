package navdata

import (
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Which state a facility belongs to.
//
// A controller works to its own state's air traffic order
// (docs/national-standards.md), and an airport position knows its state
// because apt.dat leads every field with one. A centre does not: atc.dat names
// Toronto's controller, draws its boundary and lists its channels, and says
// nothing about which country it is in. Nor may one be read off the
// identifier, for the reason no airport's is: a code is a label, and the
// console has already sent a pilot to the wrong controller once by reading
// meaning into one.
//
// The country is in the other file. A centre is the state whose airports lie
// under its boundary — every field under CZYZ publishes "CAN Canada", every
// field under EDGG "DEU Germany" — so a centre is given the country most of
// the airports inside it publish. Its whole column is asked, not its floor,
// because an upper area centre whose airspace starts at FL245 still lies over
// its state's fields. A centre with no airport under it, or whose fields name
// no country, gets none, and its controller keeps the wording it has always
// used.
//
// The oceanic areas are not placed this way. Their rectangles reach islands
// that are another state's — Gander's takes in the westernmost Azores — and
// the area is the state that provides the service, so the built-in table says
// it.

// PlaceFacilities gives each facility that has no country the one most of the
// airports under its airspace publish. Ties go to the alphabetically first
// code, so two builds of one dataset agree.
func PlaceFacilities(facilities []Facility, airports map[string]*Airport) {
	type field struct {
		latitude, longitude float64
		country             string
	}
	fields := make([]field, 0, len(airports))
	for _, airport := range airports {
		if airport == nil || (airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0) {
			continue
		}
		code := contract.CountryCode(airport.Country)
		if code == "" {
			continue
		}
		fields = append(fields, field{airport.LatitudeDeg, airport.LongitudeDeg, code})
	}
	for index := range facilities {
		facility := &facilities[index]
		if facility.Country != "" || len(facility.Airspace) == 0 {
			continue
		}
		counts := map[string]int{}
		for _, candidate := range fields {
			if facility.overlies(candidate.latitude, candidate.longitude) {
				counts[candidate.country]++
			}
		}
		facility.Country = mostCommon(counts)
	}
}

// overlies reports whether any of this facility's volumes is over a point, at
// whatever height it starts.
func (f *Facility) overlies(latitude, longitude float64) bool {
	for _, volume := range f.Airspace {
		if volume.Contains(latitude, longitude, volume.FloorFt) {
			return true
		}
	}
	return false
}

func mostCommon(counts map[string]int) string {
	codes := make([]string, 0, len(counts))
	for code := range counts {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	best, most := "", 0
	for _, code := range codes {
		if counts[code] > most {
			best, most = code, counts[code]
		}
	}
	return best
}
