package center

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// What Center can find out, beyond what it holds (docs/architecture/lookups.md).
//
// A centre controller asked about another field does not say "unable": they
// read it off another display. These are the displays Center has. Each lookup
// is a kind of question with an argument — any airport the dataset knows, any
// fix near the aircraft, one of the services a field publishes — so a handful
// of entries answer a great many questions. The model chooses which; the
// value is read here, and said in Center's words, like every other fact.

// The lookups Center offers, as keys.
const (
	lookupWeather   = "field_weather"
	lookupATIS      = "field_atis"
	lookupFrequency = "facility_frequency"
	lookupDistance  = "distance_to"
	lookupElevation = "field_elevation"
)

// services are the positions a field publishes that a pilot might ask Center
// for the frequency of, as the model writes them and as the role they are.
var services = map[string]contract.Role{
	"delivery": contract.RoleDelivery, "ground": contract.RoleGround, "tower": contract.RoleTower,
	"departure": contract.RoleDeparture, "approach": contract.RoleApproach,
}

// lookups is what Center can find out for this flight, given the ports it has.
func (m *Module) lookups(ctx context.Context, input contract.Input) []answer.Lookup {
	var offered []answer.Lookup
	// The aircraft's own readings need no port: they arrive with it.
	if reading, shown := readingLookup(input.World.Ownship); shown {
		offered = append(offered, reading)
	}
	if m.airports == nil {
		return offered
	}
	airport := answer.Arg{Name: "icao", Accept: func(value string) (string, bool) {
		return m.knownAirport(ctx, value)
	}}
	if m.weather != nil {
		offered = append(offered, answer.Lookup{Key: lookupWeather, Args: []answer.Arg{airport},
			Detail: "the latest weather observation at an airport: wind, visibility, cloud, temperature and altimeter setting"})
	}
	if m.atis != nil {
		offered = append(offered, answer.Lookup{Key: lookupATIS, Args: []answer.Arg{airport},
			Detail: "the ATIS an airport is broadcasting: its information letter, runway in use and frequency"})
	}
	if m.stations != nil {
		offered = append(offered, answer.Lookup{Key: lookupFrequency,
			Args:   []answer.Arg{airport, {Name: "service", Values: []string{"delivery", "ground", "tower", "departure", "approach"}}},
			Detail: "the published frequency of one of an airport's ATC positions"})
	}
	offered = append(offered,
		answer.Lookup{Key: lookupDistance, Args: []answer.Arg{{Name: "point", Accept: func(value string) (string, bool) {
			return m.knownPoint(ctx, input, value)
		}}}, Detail: "how far the aircraft is from an airport (ICAO) or a named fix, and roughly how long at its speed"},
		answer.Lookup{Key: lookupElevation, Args: []answer.Arg{airport},
			Detail: "an airport's published field elevation"},
	)
	if ask, reachable := m.askLookup(ctx, input); reachable {
		offered = append(offered, ask)
	}
	return offered
}

func (m *Module) knownAirport(ctx context.Context, value string) (string, bool) {
	icao := strings.ToUpper(strings.TrimSpace(value))
	if len(icao) != 4 || m.airports == nil {
		return "", false
	}
	if _, found, err := m.airports.Airport(ctx, icao); err != nil || !found {
		return "", false
	}
	return icao, true
}

func (m *Module) knownPoint(ctx context.Context, input contract.Input, value string) (string, bool) {
	if icao, ok := m.knownAirport(ctx, value); ok {
		return icao, true
	}
	if _, found := m.fixAt(ctx, input, value); found {
		return strings.ToUpper(strings.TrimSpace(value)), true
	}
	return "", false
}

func (m *Module) fixAt(ctx context.Context, input contract.Input, ident string) (geo.Point, bool) {
	if m.fixes == nil {
		return geo.Point{}, false
	}
	own := input.World.Ownship
	fix, found, err := m.fixes.Fix(ctx, strings.ToUpper(strings.TrimSpace(ident)), own.LatitudeDeg, own.LongitudeDeg)
	if err != nil || !found {
		return geo.Point{}, false
	}
	return geo.At(fix.LatitudeDeg, fix.LongitudeDeg), true
}

// lookedUp is one lookup, read and said. Empty when the value turns out not to
// be there, which drops it from the answer rather than putting a guess on it.
func (m *Module) lookedUp(ctx context.Context, input contract.Input, call answer.Call) contract.Words {
	standard := input.Station.Standard()
	switch call.Key {
	case lookupWeather:
		if m.weather == nil {
			return nil
		}
		observation, found, err := m.weather.Observed(ctx, call.Args[0])
		if err != nil || !found {
			return nil
		}
		if !observation.ObservedAt.IsZero() && !input.OccurredAt.IsZero() &&
			input.OccurredAt.Sub(observation.ObservedAt) > observationGood {
			return nil
		}
		return weatherWords(m.fieldWords(ctx, call.Args[0]), observation, standard)
	case lookupATIS:
		if m.atis == nil {
			return nil
		}
		broadcast, published, err := m.atis.Current(ctx, call.Args[0])
		if err != nil || !published || broadcast.FrequencyHz == 0 {
			return nil
		}
		place := m.fieldWords(ctx, call.Args[0])
		on := frequency(broadcast.FrequencyHz, standard)
		if broadcast.Current() {
			parts := []contract.Words{line("atis_information", "place", place, "letter", contract.SpellOut(broadcast.Letter))}
			if runway := strings.TrimSpace(broadcast.RunwayInUse); runway != "" {
				parts = append(parts, line("runway_in_use", "runway", spokenRunway(runway)))
			}
			parts = append(parts, line("atis_is_on", "frequency", on))
			return joined(", ", parts...)
		}
		return line("place_atis_is_on", "place", place, "frequency", on)
	case lookupFrequency:
		role, known := services[call.Args[1]]
		if !known || m.stations == nil {
			return nil
		}
		station, found := m.published(ctx, call.Args[0], role, input.World.Ownship)
		if !found || station.FrequencyHz == 0 {
			return nil
		}
		return line("position_is_on", "position", spokenPosition(m.calledAs(ctx, station)),
			"frequency", frequency(station.FrequencyHz, standard))
	case lookupDistance:
		return m.distanceWords(ctx, input, call.Args[0])
	case lookupReading:
		return readingWords(input.World.Ownship, call.Args[0], standard)
	case lookupElevation:
		airport, found, err := m.airports.Airport(ctx, call.Args[0])
		if err != nil || !found {
			return nil
		}
		return line("field_elevation", "place", m.fieldWords(ctx, call.Args[0]),
			"feet", digits(strconv.Itoa(int(math.Round(airport.ElevationFt)))))
	}
	return nil
}

// distanceWords is "you are one two zero miles west of Ottawa, about one six
// minutes at your present speed".
func (m *Module) distanceWords(ctx context.Context, input contract.Input, point string) contract.Words {
	own := input.World.Ownship
	if own.LatitudeDeg == 0 && own.LongitudeDeg == 0 {
		return nil
	}
	var place geo.Point
	var named string
	if airport, found, err := m.airports.Airport(ctx, point); err == nil && found {
		place, named = geo.At(airport.LatitudeDeg, airport.LongitudeDeg), m.fieldWords(ctx, point)
	} else if fix, found := m.fixAt(ctx, input, point); found {
		place, named = fix, point
	} else {
		return nil
	}
	aircraft := geo.At(own.LatitudeDeg, own.LongitudeDeg)
	miles := aircraft.DistanceNM(place)
	if miles < 1 {
		return line("you_are_over", "place", named)
	}
	said := line("you_are_distance", "distance", spokenDistance(miles),
		"direction", spokenCompass(compass(place.BearingTo(aircraft))), "place", named)
	if own.GroundspeedKts > 60 {
		minutes := int(math.Round(miles / own.GroundspeedKts * 60))
		if minutes >= 1 {
			said = joined(", ", said, line("about_minutes", "minutes", digits(strconv.Itoa(minutes))))
		}
	}
	return said
}

// compass is a bearing as one of eight directions.
func compass(bearing float64) string {
	names := []string{"north", "northeast", "east", "southeast", "south", "southwest", "west", "northwest"}
	index := int(math.Round(math.Mod(bearing+360, 360)/45)) % 8
	return names[index]
}
