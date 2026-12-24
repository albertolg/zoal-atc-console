package routing

import (
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The question, and it is deliberately a small one.
//
// The model is given the field, the positions the field publishes for one role
// with the names the field gave them, and where the aeroplane is in relation to
// the field. It returns which frequency works it. It is told nothing about what
// the aircraft asked for, what phase of flight it is in, or what the controller
// intends to say, because none of that bears on which piece of an aerodrome a
// position is responsible for — and a prompt that carried it would be inviting
// the model into a decision that is not this one.
//
// Everything geometric is worked out before the question is asked. The bearing
// and the distance arrive as words because a model reasoning about latitude
// arithmetic is a model getting it wrong slowly; reading "Ground South" against
// "south-southwest of the field" is the part it is actually good at.
func sectorPrompt(facility string, airport navdata.Airport, role contract.Role,
	candidates []contract.StationView, where aircraftPlace) string {

	var b strings.Builder
	b.WriteString("You are reading an aerodrome's own published radio positions.\n\n")

	name := strings.TrimSpace(airport.Name)
	if name == "" {
		name = facility
	}
	_, _ = fmt.Fprintf(&b, "Airport: %s (%s)\n", name, facility)
	_, _ = fmt.Fprintf(&b, "Role: %s\n\n", role)

	b.WriteString("This field publishes more than one position for that role. " +
		"These are the names it publishes them under, exactly as written:\n\n")
	for _, station := range candidates {
		label := strings.TrimSpace(station.Name)
		if label == "" {
			label = "(no name published)"
		}
		_, _ = fmt.Fprintf(&b, "- frequency_hz %d, published as %q\n", station.FrequencyHz, label)
	}

	movement := "airborne near the field"
	if where.OnGround {
		movement = "on the ground"
	}
	if where.Bearing == "" {
		_, _ = fmt.Fprintf(&b, "\nAn aircraft is %s, %s.\n\n", movement, where.Distance)
	} else {
		_, _ = fmt.Fprintf(&b, "\nAn aircraft is %s, %s %s of the airport reference point.\n\n",
			movement, where.Distance, where.Bearing)
	}

	b.WriteString(`Which of those positions works that aircraft?

Decide only from what the published names say. A name like "Ground North" or
"South Tower" names a part of the field, and the aircraft belongs to the
position whose part it is in. A name like "Center", "Inner" or "Main" usually
means the middle of the field rather than a compass direction. A name that
identifies a terminal, apron or ramp works the aircraft parked on it.

If the names do not distinguish the positions geographically at all — two
positions both published as "Departures", or names that are only numbers — then
nothing in this data says which one works the aircraft. Say so with a low
confidence rather than guessing: a wrong split is worse than no split, because
the caller has a safe answer without you.

Reply with one JSON object and nothing after it:

{"frequency_hz": "<one of the frequency_hz values above>", "confidence": <0.0 to 1.0>}

confidence is how strongly the published names themselves place the aircraft.
Use 0.0 and any frequency_hz when the names carry no geography.`)

	return b.String()
}
