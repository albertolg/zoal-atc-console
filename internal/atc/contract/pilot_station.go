package contract

import (
	"context"
	"strings"
	"unicode"
)

var positionAbbreviations = map[string]string{
	"gnd": "Ground", "grd": "Ground", "twr": "Tower",
	"del": "Delivery", "clnc": "Clearance", "dlv": "Clearance", "cld": "Clearance", "clr": "Clearance",
	"app": "Approach", "apr": "Approach", "arr": "Arrival", "rdr": "Radar",
	"dep": "Departure", "tml": "Terminal", "ctr": "Center", "cntr": "Center", "acc": "Center",
}

var positionLabels = map[string]string{
	"ground": "Ground", "tower": "Tower", "clearance": "Clearance", "delivery": "Delivery",
	"approach": "Approach", "arrival": "Arrival", "departure": "Departure", "terminal": "Terminal",
	"center": "Center", "centre": "Centre", "oceanic": "Oceanic", "control": "Control",
	"radar": "Radar", "director": "Director",
}

var positionQualifiers = map[string]bool{
	"north": true, "south": true, "east": true, "west": true,
	"low": true, "high": true, "inner": true, "outer": true, "upper": true,
	"lower": true, "final": true,
}

// PilotStationName is the radio address for generated pilot calls. Keep a
// published name that identifies the place, such as Ottawa Terminal. A bare
// position label such as GND gets its airport's city or name when available.
func PilotStationName(ctx context.Context, station StationView, airports Airports, fallback string) string {
	facility := strings.TrimSpace(station.Facility)
	fields := strings.FieldsFunc(station.Name, func(r rune) bool {
		return unicode.IsSpace(r) || r == '_' || r == '/'
	})
	var words, service []string
	hasPlace := false
	for _, word := range fields {
		if len(facility) == 4 && strings.EqualFold(word, facility) {
			continue
		}
		if expanded, ok := positionAbbreviations[strings.ToLower(word)]; ok {
			word = expanded
		}
		name := strings.ToLower(word)
		switch label := positionLabels[name]; {
		case label != "":
			service = append(service, label)
		case !positionQualifiers[name] && strings.Trim(name, "0123456789") != "":
			hasPlace = true
		}
		words = append(words, word)
	}
	if hasPlace {
		return strings.Join(words, " ")
	}
	if len(service) > 0 {
		fallback = strings.Join(service, " ")
	}
	if airports != nil && facility != "" {
		if airport, found, err := airports.Airport(ctx, facility); err == nil && found {
			place := strings.TrimSpace(airport.City)
			if place == "" {
				place = strings.TrimSpace(airport.Name)
			}
			if place != "" && !strings.EqualFold(place, facility) {
				return place + " " + fallback
			}
		}
	}
	return fallback
}
