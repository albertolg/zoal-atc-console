package contract

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// NearbyAirport is one field close to a point, as the dataset's index has it.
type NearbyAirport struct {
	ICAO       string
	Name       string
	DistanceNM float64
}

// NearbyAirports is every published field within a distance of a point,
// nearest first. Airports answers about a field somebody has already named;
// this is for when nobody has.
type NearbyAirports interface {
	Near(ctx context.Context, at geo.Point, withinNM float64) ([]NearbyAirport, error)
}

// NearbyAirportsFunc adapts a function, for tests and small compositions.
type NearbyAirportsFunc func(ctx context.Context, at geo.Point, withinNM float64) ([]NearbyAirport, error)

func (f NearbyAirportsFunc) Near(ctx context.Context, at geo.Point, withinNM float64) ([]NearbyAirport, error) {
	return f(ctx, at, withinNM)
}

// nearFieldNM is how far away a field may be and still be one an aircraft in an
// emergency is offered, or one a half-heard name meant.
const nearFieldNM = 100

// LandingFields finds the field an aircraft in an emergency can land at: the
// one it named, however that was said and transcribed, or the nearest that can
// take it.
//
// It is shared because which field "K-U-P-U-B" is has no role in it. It
// authorizes nothing and says nothing: it returns an identifier, and the role
// decides what to do about it and says the field's name back to the pilot, so
// a wrong one is heard. Every port is optional, and a missing one finds less.
type LandingFields struct {
	Airports Airports
	Nearby   NearbyAirports
	Surfaces Surfaces
	Fixes    Fixes
	Wake     WakeCategories
	Sizes    AircraftSizes
}

// SaidField is what there is to find a named field from.
type SaidField struct {
	// Transcript is the pilot's own words, read only for letters said one at a
	// time.
	Transcript string
	// Slots are what the judge wrote down as an airport or a fix, best first.
	Slots []string
	// Held is the field already known to be where the aircraft is going.
	Held string
	From geo.Point
}

// Identified is the field a pilot named by its identifier, and empty where
// there was none.
//
// The identifier is a transcript of somebody flying an emergency. Over Pueblo
// "K P U B" came out as "K-U-P-U-B" and then as "Kilo, Bravo, Uniform, Bravo",
// which is Broken Bow, Nebraska (Center C101). So once the field is known, one a
// letter away from it is the same field, unless it is another field close by;
// and where it is not, one letter too many is dropped where that leaves exactly
// one field close by.
func (f *LandingFields) Identified(ctx context.Context, said SaidField) string {
	if f.Airports == nil {
		return ""
	}
	candidates := said.Slots
	if spelled := SpelledIdentifier(said.Transcript); spelled != "" {
		// The letters are the pilot's, not the model's.
		candidates = append([]string{spelled}, candidates...)
	}
	for _, each := range candidates {
		ident := strings.NewReplacer("-", "", " ", "", ".", "", ",", "").Replace(strings.ToUpper(each))
		if len(ident) < 3 || len(ident) > 5 {
			continue
		}
		known := ""
		if len(ident) == 4 {
			if _, found, err := f.Airports.Airport(ctx, ident); err == nil && found {
				known = ident
			}
		}
		if known != "" && (said.Held == "" || known == said.Held || f.closeBy(ctx, said.From, known)) {
			return known
		}
		if said.Held != "" && oneLetterApart(ident, said.Held) {
			return said.Held
		}
		if known != "" {
			return known
		}
		if len(ident) == 5 && !f.isFix(ctx, said.From, ident) {
			if field := f.oneLetterTooMany(ctx, said.From, ident); field != "" {
				return field
			}
		}
	}
	return ""
}

// Named is the field close by that a pilot called by its name: "landing
// Pueblo". Where several share the words, it is the one sharing most of them
// that can take the aircraft, and the nearest of those.
func (f *LandingFields) Named(ctx context.Context, said string, ownship AircraftState) string {
	wanted := airportWords(said)
	if f.Nearby == nil || len(wanted) == 0 {
		return ""
	}
	fields, err := f.Nearby.Near(ctx, ownship.Position(), nearFieldNM)
	if err != nil {
		return ""
	}
	best, bestScore := "", 0
	for _, field := range fields {
		score := 0
		for word := range airportWords(field.Name) {
			if _, shared := wanted[word]; shared {
				score += 2
			}
		}
		if score == 0 || score+1 <= bestScore {
			continue
		}
		if f.takes(ctx, field.ICAO, ownship.AircraftType) {
			score++
		}
		if score > bestScore {
			best, bestScore = field.ICAO, score
		}
	}
	return best
}

// Nearest is the nearest field that can take the aircraft.
func (f *LandingFields) Nearest(ctx context.Context, ownship AircraftState) (Airport, bool) {
	if f.Nearby == nil || f.Airports == nil || f.Surfaces == nil {
		return Airport{}, false
	}
	if ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0 {
		return Airport{}, false
	}
	fields, err := f.Nearby.Near(ctx, ownship.Position(), nearFieldNM)
	if err != nil {
		return Airport{}, false
	}
	for _, field := range fields {
		if !f.takes(ctx, field.ICAO, ownship.AircraftType) {
			continue
		}
		if airport, found, err := f.Airports.Airport(ctx, field.ICAO); err == nil && found {
			return airport, true
		}
	}
	return Airport{}, false
}

// takes reports a field with a runway long enough for a type.
//
// The dataset says how long a runway is and not what it is made of, so for
// anything but a light propeller aircraft the field must also publish an
// instrument approach: that is a paved runway somebody maintains, and a ranch
// strip long enough for a 757 is not.
func (f *LandingFields) takes(ctx context.Context, icao, designator string) bool {
	if f.Surfaces == nil || f.Airports == nil {
		return false
	}
	needed := f.runwayNeededFt(ctx, designator)
	surface, found, err := f.Surfaces.Surface(ctx, icao)
	if err != nil || !found {
		return false
	}
	longest := 0.0
	for _, runway := range surface.Runways {
		if len(runway.Ends) == 2 {
			from := geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
			to := geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg)
			longest = max(longest, from.DistanceNM(to)*feetPerNauticalMile)
		}
	}
	if longest < needed {
		return false
	}
	if needed <= lightRunwayFt {
		return true
	}
	airport, found, err := f.Airports.Airport(ctx, icao)
	if err != nil || !found {
		return false
	}
	for _, procedure := range airport.Procedures {
		if procedure.Kind == ProcedureApproach {
			return true
		}
	}
	return false
}

const feetPerNauticalMile = geo.MetersPerNauticalMile / 0.3048

// How much runway an aircraft is offered. These are this console's, not a
// published table: nothing here holds a landing distance by type, so each is
// round and generous for an emergency landing at its class.
const (
	lightRunwayFt = 2500
	jetRunwayFt   = 5000
	heavyRunwayFt = 7000
)

// runwayNeededFt is the runway a type is offered. A type nothing is known about
// is treated as a jet.
func (f *LandingFields) runwayNeededFt(ctx context.Context, designator string) float64 {
	var wake WakeCategory
	if f.Wake != nil {
		wake, _ = f.Wake.WakeCategory(ctx, designator)
	}
	jet := false
	if f.Sizes != nil {
		if size, found := f.Sizes.AircraftSize(ctx, designator); found {
			jet = strings.EqualFold(size.Engine, "jet")
		}
	}
	switch {
	case wake == WakeHeavy || wake == WakeSuper:
		return heavyRunwayFt
	case wake == WakeLight && !jet:
		return lightRunwayFt
	}
	return jetRunwayFt
}

func (f *LandingFields) closeBy(ctx context.Context, from geo.Point, icao string) bool {
	field, found, err := f.Airports.Airport(ctx, icao)
	return err == nil && found && from.DistanceNM(geo.At(field.LatitudeDeg, field.LongitudeDeg)) <= nearFieldNM
}

func (f *LandingFields) isFix(ctx context.Context, from geo.Point, ident string) bool {
	if f.Fixes == nil {
		return false
	}
	_, found, err := f.Fixes.Fix(ctx, ident, from.LatitudeDeg, from.LongitudeDeg)
	return err == nil && found
}

// oneLetterTooMany is the one field close by that an identifier names with one
// of its letters dropped, and nothing where there are none or several.
func (f *LandingFields) oneLetterTooMany(ctx context.Context, from geo.Point, ident string) string {
	match := ""
	for i := range ident {
		candidate := ident[:i] + ident[i+1:]
		if candidate == match || !f.closeBy(ctx, from, candidate) {
			continue
		}
		if match != "" {
			return ""
		}
		match = candidate
	}
	return match
}

// oneLetterApart reports two identifiers that differ by one letter changed,
// added or dropped.
func oneLetterApart(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) == len(b) {
		return i == len(a) || a[i+1:] == b[i+1:]
	}
	return a[i:] == b[i+1:]
}

// SharesAirportName reports two names with a word in common that says which
// airport it is: "Toronto International Airport" and "Toronto Pearson Intl".
func SharesAirportName(a, b string) bool {
	words := airportWords(b)
	for word := range airportWords(a) {
		if _, shared := words[word]; shared {
			return true
		}
	}
	return false
}

// NamesAirport reports words that say which airport, as "the nearest airport"
// does not.
func NamesAirport(said string) bool { return len(airportWords(said)) > 0 }

// airportWords are the words of an airport's name that say which airport it
// is: "Toronto International Airport" is "toronto".
func airportWords(name string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, word := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if _, generic := genericAirportWords[word]; !generic && len(word) > 1 {
			out[word] = struct{}{}
		}
	}
	return out
}

var genericAirportWords = map[string]struct{}{
	"international": {}, "intl": {}, "airport": {}, "aerodrome": {}, "airfield": {}, "field": {},
	"regional": {}, "rgnl": {}, "municipal": {}, "muni": {}, "memorial": {}, "county": {}, "executive": {},
	"intercontinental": {}, "the": {}, "to": {}, "back": {}, "of": {}, "and": {}, "at": {}, "in": {},
	"city": {}, "metropolitan": {}, "landing": {}, "nearest": {}, "closest": {}, "departure": {},
}

// SpelledIdentifier is the longest run of four or five letters said one at a
// time, in the phonetic alphabet or as themselves: "Kilo, Papa, Uniform, Bravo"
// and "K-P-U-B". It is read here because the model, given "K-U-P-U-B", wrote
// KUPU.
func SpelledIdentifier(said string) string {
	best, run := "", ""
	flush := func() {
		if (len(run) == 4 || len(run) == 5) && len(run) > len(best) {
			best = run
		}
		run = ""
	}
	said = strings.ReplaceAll(strings.ToUpper(said), "X-RAY", "XRAY")
	for _, word := range strings.FieldsFunc(said, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) {
		letter, phonetic := SpelledLetter(word)
		switch {
		case phonetic:
			run += letter
		case len(word) == 1 && word[0] >= 'A' && word[0] <= 'Z':
			run += word
		default:
			flush()
		}
	}
	flush()
	return best
}
