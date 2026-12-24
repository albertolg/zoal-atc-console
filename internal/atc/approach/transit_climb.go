package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// climbThrough climbs an aircraft passing through toward the level it is
// going to, as high as this position's own sky reaches over it, with "expect
// higher from" whoever owns the sky above (A76).
//
// A terminal controller assigns any altitude inside the airspace delegated
// to it and none outside it, and transfers the aircraft before it leaves
// (FAA JO 7110.65 2-1-14, 5-4-5; ICAO Doc 4444 Chapter 10, transfer of
// control): a transit through a TMA is climbed by the TMA and then handed to
// the area controller above. Out of Seville on 30 November MML101, filed for flight level three
// five zero, was worked as passing through and given no climb at all; a
// transit level well under the top of the TMA would have been held there
// until it flew out of the side. Once it is at the top, onward hands it to
// the level above (transit.go).
//
// The same three facts as Departure's climbOn (P56), and nothing read from
// phase of flight: the aircraft is at the level it was given, the flight is
// filed higher, and the levels above it are positively this position's.
func (m *Module) climbThrough(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if m.airspace == nil || state.HandedTo != "" || len(state.AlertedTracks) > 0 || awaitingReadback(state) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	assigned := m.standingLevel(ctx, state, input)
	if assigned <= 0 || ownship.AltitudeFtMSL < float64(assigned-transitTopMarginFt) {
		// Nothing known it was given, or still climbing to it: the next
		// level is asked for at the top of this one.
		return contract.Outcome{}, false, nil
	}
	going := m.filedLevel(ctx, input)
	if going <= assigned || m.descendingFor(ctx, input, going) {
		// Nothing higher filed, or close enough to its destination that it is
		// coming down, not going up (A77).
		return contract.Outcome{}, false, nil
	}
	ceiling := m.transitCeiling(ctx, input, assigned, going)
	if ceiling <= assigned {
		return contract.Outcome{}, false, nil
	}
	level, exact := m.clearLevel(ctx, input, ceiling)
	if !exact {
		if level <= assigned {
			// Traffic above: the climb waits for it, and the next report
			// asks again.
			return contract.Outcome{}, false, nil
		}
	} else {
		level = ceiling
	}
	next := ""
	if level == ceiling && going > ceiling {
		next = m.aboveCeiling(ctx, input, ceiling)
	}
	outcome, err := m.issueLevel(ctx, rec, input, level,
		transitClimbWords(input.Flight.Callsign, level, m.airportFor(ctx, input), next))
	return outcome, true, err
}

// transitTopMarginFt is how close to the level it was given an aircraft is
// taken to have reached it.
const transitTopMarginFt = 300

// maxTransitProbes bounds the walk up through this position's sky.
const maxTransitProbes = 60

// standingLevel is the level the aircraft is flying to now: the one this
// position gave, the one standing for it on the shared board, and the strip's.
func (m *Module) standingLevel(ctx context.Context, state State, input contract.Input) int {
	if level, known := assignedLevel(state); known {
		return level
	}
	if level := int(m.assignedLevel(ctx, input)); level > 0 {
		return level
	}
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found &&
			strip.Cleared() && !strip.ClimbVia && !strip.PublishedClimb {
			return strip.AltitudeFt
		}
	}
	return 0
}

// filedLevel is the level the flight is going to: the cruise on its strip,
// and failing that the one it filed. What the pilot has set in the altitude
// window is not a level anybody gave or filed, and climbs nobody.
func (m *Module) filedLevel(ctx context.Context, input contract.Input) int {
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found && strip.CruiseAltitudeFt > 0 {
			return strip.CruiseAltitudeFt
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			return int(plan.CruiseAltitudeFt)
		}
	}
	return 0
}

// transitCeiling is the highest thousand feet above the level given, up to
// the level filed, that is positively this position's sky over the aircraft.
// Zero where the level above it is already somebody else's.
func (m *Module) transitCeiling(ctx context.Context, input contract.Input, assigned, going int) int {
	ownship := input.World.Ownship
	highest := 0
	level := (assigned/levelStepFt + 1) * levelStepFt
	for probe := 0; probe < maxTransitProbes && level <= going; probe++ {
		if !m.ownSkyAt(ctx, input, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(level)) {
			break
		}
		highest = level
		level += levelStepFt
	}
	return highest
}

// aboveCeiling is the position whose sky is over this position's at the
// aircraft, as it is said, or empty where nobody publishes one.
func (m *Module) aboveCeiling(ctx context.Context, input contract.Input, ceiling int) string {
	ownship := input.World.Ownship
	above, found, err := m.airspace.Controller(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(ceiling+levelStepFt))
	if err != nil || !found || above.ID == input.Station.ID ||
		strings.EqualFold(above.Facility, input.Station.Facility) {
		return ""
	}
	return stationWords(above)
}

// transitClimbWords is "climb flight level two four zero, expect higher from
// Madrid Center".
func transitClimbWords(callsign string, feet int, field contract.Airport, next string) contract.Words {
	words := assignWords(verbClimb, feet, field)
	if next != "" {
		words = joined(", ", words, line("expect_higher_from", "position", literal(next)))
	}
	return address(callsign, then(words, "."))
}
