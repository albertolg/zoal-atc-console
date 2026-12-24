package center

import (
	"context"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival goes to its own approach.
//
// Inbound to Auckland at FL390, 200 miles out, AC21 was handed by Auckland
// Centre to Gisborne Approach, a field 349 miles away it was not going to,
// because the published sky said Gisborne's terminal area was where it was
// (C72). The dataset was wrong about that sky, and is fixed; but an arrival
// handed to another field's approach on airspace alone is the decision to
// refuse even when the sky is right.
//
// Not every such handoff is wrong. A terminal facility often works several
// fields and is published by each of them: New York's approach is listed by
// JFK, LaGuardia, Newark and Teterboro, SoCal's by Los Angeles, Ontario, San
// Diego and Burbank, with the same name and frequencies shared between them.
// An arrival for LAX descending into the part of SoCal published under Ontario
// is in its own approach's sky. And an aircraft low enough to be crossing a
// neighbouring terminal area on the way — below ten thousand feet, where
// facilities hand traffic from one to the next — goes through that approach,
// which works it as passing through. What is refused is a handoff of an arrival
// to a terminal position that works nothing of its destination's, from up in
// the centre's own levels.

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
