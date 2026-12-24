package approach

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A runway the pilot asks for that is not the one in use.
//
// The runway in use is the field's, chosen by the wind or a runway use
// programme, "unless use of another runway ... is requested by the pilot"
// (FAA JO 7110.65 3-5-1). ATC honours the request "as soon as is operationally
// practicable" and expects the pilot's cooperation so a traffic flow is not
// disrupted or a conflicting pattern created (AIM 4-3-6), and whoever works an
// aircraft on another runway states the runway in use (3-5-1b). A tailwind is
// said with its direction and speed (3-5-3).
//
// The same direction as the flow is a parallel or a neighbour, and is given.
// The other direction is an aircraft meeting the flow head on: a facility
// working opposite direction operations fixes cutoff points for every arrival
// and departure pair (FAA JO 7210.3, opposite direction operations) and this
// console has none, so it is given only when nobody else is working the field
// and refused, with the runway to expect, when anybody is.
//
// Into Chicago AC21 asked for the ILS to 10C in a west flow, the model kept the
// approach and dropped the runway, and Approach vectored for 27R without a
// word about the request (A21). Had the runway come through it would have been
// given, against every other arrival at O'Hare.

const (
	// opposingTrafficNM and opposingTrafficFt are the airspace an arrival or
	// departure working the field is in: the terminal area's floor of the
	// approach, inside the distance a downwind begins.
	opposingTrafficNM = vectorsStartNM
	opposingTrafficFt = 10000.0
)

// runwayRequest is what this position says about a runway the pilot named:
// nothing to add where it is the runway in use or the field publishes none, a
// preface stating the runway in use where another is given, and the refusal
// where it cannot be.
func (m *Module) runwayRequest(ctx context.Context, input contract.Input, field contract.Airport, requested string) (preface, refusal contract.Words) {
	inUse, known := m.runwayInUse(ctx, input)
	if !known || contract.NormalizeRunway(inUse) == contract.NormalizeRunway(requested) {
		return nil, nil
	}
	callsign := input.Flight.Callsign
	inUseWords := line("runway_in_use", "runway", spokenRunway(inUse))
	if !opposite(requested, inUse) {
		return inUseWords, nil
	}
	if m.workingTheField(input, field) {
		parts := []contract.Words{line("unable_runway", "runway", spokenRunway(requested)), line("traffic_word"), inUseWords}
		if procedure, runway, expecting := m.expectedApproach(ctx, input, inUse); expecting {
			if m.visualExpected(ctx, input, field) {
				parts = append(parts, line("expect_visual", "runway", spokenRunway(runway)))
			} else {
				parts = append(parts, line("expect_approach", "approach", approachRunway(approachName(procedure), runway)))
			}
		}
		return nil, address(callsign, then(joined(", ", parts...), "."))
	}
	if observation, fresh := m.observed(ctx, input); fresh {
		if wind := windWords(observation.Wind, m.standard(ctx, input)); wind != nil {
			inUseWords = joined(", ", inUseWords, wind)
		}
	}
	return inUseWords, nil
}

// workingTheField reports another aircraft arriving or departing: airborne,
// low and close enough to be in the flow a reciprocal runway would meet.
func (m *Module) workingTheField(input contract.Input, field contract.Airport) bool {
	for _, track := range input.World.Tracks {
		if track.OnGround || track.AltitudeFtMSL > opposingTrafficFt {
			continue
		}
		fieldPosition := field.Position()
		if fieldPosition.DistanceNM(track.Position()) <= opposingTrafficNM {
			return true
		}
	}
	return false
}

// opposite reports two runways more than ninety degrees apart, which is two
// aircraft landing toward each other.
func opposite(a, b string) bool {
	headingA, knownA := runwayHeading(a)
	headingB, knownB := runwayHeading(b)
	return knownA && knownB && math.Abs(angleBetween(headingA, headingB)) > 90
}

// runwayHeading is the direction a runway's number names.
func runwayHeading(ident string) (float64, bool) {
	number, err := strconv.Atoi(strings.TrimRight(contract.NormalizeRunway(ident), "LRC"))
	if err != nil || number < 1 || number > 36 {
		return 0, false
	}
	return float64(number * 10), true
}

// windWords is the field's reported wind, said.
func windWords(wind contract.Wind, standard contract.Standard) contract.Words {
	// North America says "wind two seven zero at one five"; ICAO and the UK
	// say the units, "wind two seven zero degrees one five knots".
	lines := contract.WindLines{Calm: "wind_calm", Variable: "wind_variable_at", Steady: "wind_at", Gusting: "gusting"}
	if standard.ICAOFamily() {
		lines.Variable, lines.Steady, lines.Unit = "wind_variable", "wind_degrees", "knots"
	}
	return messages.Wind(wind, lines)
}
