package center

import (
	"context"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival goes to its own approach, not to whichever terminal area the
// airspace file says it is over.
//
// Not every handoff to another field's terminal position is wrong. A terminal
// facility often works several fields and is published by each of them under
// the same name or frequencies: SoCal's by Los Angeles, Ontario, San Diego and
// Burbank. And an aircraft low enough to be crossing a neighbouring terminal
// area on the way, below ten thousand feet, is worked by that approach as
// passing through. What is refused is a handoff of an arrival, from up in the
// centre's own levels, to a terminal position that works nothing of its
// destination's.

// lowTransitFt is the altitude at and below which an aircraft crossing a
// terminal area that is not its destination's is that area's to work.
const lowTransitFt = 10000

// terminal reports a terminal role.
func terminal(role contract.Role) bool {
	return role == contract.RoleApproach || role == contract.RoleDeparture
}

// notThisArrivals is a terminal position this aircraft is not to be handed to
// on airspace alone: another field's approach, from the centre's own levels.
func (m *Module) notThisArrivals(ctx context.Context, input contract.Input, position contract.StationView) bool {
	return terminal(position.Role) && input.World.Ownship.AltitudeFtMSL > lowTransitFt &&
		!m.worksDestination(ctx, input, position)
}

// worksDestination reports whether a terminal position is the approach control
// of this aircraft's destination: the destination's own, one published by it
// under the same facility name or on the same channel, or any at all where the
// destination publishes none of its own.
func (m *Module) worksDestination(ctx context.Context, input contract.Input, position contract.StationView) bool {
	destination, _, filed := m.filed(ctx, input)
	if !filed || m.stations == nil {
		return true
	}
	if strings.EqualFold(position.Facility, destination) {
		return true
	}
	published, err := m.stations.At(ctx, destination)
	if err != nil {
		return true
	}
	own := 0
	name := terminalName(position.Name)
	for _, candidate := range published {
		if !terminal(candidate.Role) {
			continue
		}
		own++
		if candidate.FrequencyHz != 0 && candidate.FrequencyHz == position.FrequencyHz {
			return true
		}
		if name != "" && terminalName(candidate.Name) == name {
			return true
		}
	}
	return own == 0
}

// terminalName is the facility a terminal position is published under, without
// the words saying what kind of position it is or which of several it is:
// "SOCAL APP 1" and "SOCAL APP/DEP" are both SOCAL, "NEW YORK DEP" is NEW YORK.
// A position published as "APP" alone names no facility.
func terminalName(name string) string {
	var kept []string
	for _, word := range strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool {
		return !unicode.IsLetter(r)
	}) {
		switch word {
		case "APP", "APPROACH", "DEP", "DEPARTURE", "ARR", "ARRIVAL", "DIRECTOR", "RADAR",
			"TERMINAL", "TMA", "CONTROL", "CTL", "FINAL", "PRM":
			continue
		}
		kept = append(kept, word)
	}
	return strings.Join(kept, " ")
}
