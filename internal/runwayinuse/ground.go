package runwayinuse

import (
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Which part of a field each of its Ground positions works.
//
// A large field publishes several Ground frequencies and gives each an area.
// The FAA writes it down for the United States as a side of the field ("EAST")
// or as the runways a position serves ("RWY 08L/26R, 08R/26L"); elsewhere a
// chart says it and the table records it. Routing reads this to name the
// position that works an aircraft where it is
// (docs/architecture/traffic-flow.md).

// GroundPosition is one Ground frequency and the area it works: a side of the
// field or the runways it serves, never both.
type GroundPosition struct {
	// FrequencyMHz is the published frequency, as a chart writes it: 121.85.
	FrequencyMHz float64 `yaml:"frequency"`
	// Side is the part of the field as a compass word: north, southwest, or
	// center for the middle.
	Side string `yaml:"side"`
	// Runways are the runways the position serves, as "08L/26R" or one end.
	Runways []string `yaml:"runways"`
}

// Hz is the frequency as a channel.
func (g *GroundPosition) Hz() contract.FrequencyHz {
	return contract.FrequencyHz(g.FrequencyMHz*1000+0.5) * 1000
}

// GroundSplit is how a field with nothing published is divided.
type GroundSplit struct {
	// Divider is "parallel" for strips along the main runways, which is what is
	// done unasked, "perpendicular" for strips across them, and "none" for a
	// field whose further frequencies are spares and work no area of their own.
	Divider string `yaml:"divider"`
}

// Ground dividers.
const (
	DividerParallel      = "parallel"
	DividerPerpendicular = "perpendicular"
	DividerNone          = "none"
)

// GroundSides are the compass words a side may be, with the bearing each lies
// on from the middle of the field. Center has none.
var GroundSides = map[string]float64{
	"north": 0, "northeast": 45, "east": 90, "southeast": 135,
	"south": 180, "southwest": 225, "west": 270, "northwest": 315,
}

// GroundCenter is the side that is the middle of the field.
const GroundCenter = "center"

// Ground is what the table says about a field's Ground positions: their areas,
// the way to divide it, and false where it says neither.
func Ground(icao string) ([]GroundPosition, GroundSplit, bool) {
	preference, found := preferences[strings.ToUpper(strings.TrimSpace(icao))]
	if !found || len(preference.Ground) == 0 && preference.GroundSplit.Divider == "" {
		return nil, GroundSplit{}, false
	}
	return preference.Ground, preference.GroundSplit, true
}

// checkGround refuses an entry routing could not read.
func (p *Preference) checkGround(icao string) error {
	for _, position := range p.Ground {
		if position.FrequencyMHz < 118 || position.FrequencyMHz >= 137 {
			return fmt.Errorf("runway preferences: %s ground frequency %v is not a VHF voice channel", icao, position.FrequencyMHz)
		}
		_, compass := GroundSides[position.Side]
		sided := compass || position.Side == GroundCenter
		if sided == (len(position.Runways) > 0) {
			return fmt.Errorf("runway preferences: %s ground %v needs a side or its runways, and not both", icao, position.FrequencyMHz)
		}
		for _, runway := range position.Runways {
			if contract.NormalizeRunway(runway) == "" {
				return fmt.Errorf("runway preferences: %s ground %v serves %q, which is no runway", icao, position.FrequencyMHz, runway)
			}
		}
	}
	switch p.GroundSplit.Divider {
	case "", DividerParallel, DividerPerpendicular, DividerNone:
	default:
		return fmt.Errorf("runway preferences: %s ground divider %q is not parallel, perpendicular or none", icao, p.GroundSplit.Divider)
	}
	if len(p.Ground) > 0 && p.GroundSplit.Divider != "" {
		return fmt.Errorf("runway preferences: %s gives ground positions their areas and a divider as well", icao)
	}
	return nil
}
