package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// levelIsMine is a level inside this position's published airspace.
func (m *Module) levelIsMine(ctx context.Context, input contract.Input, level int) bool {
	_, beyond := m.beyondMyAirspace(ctx, input, level)
	return !beyond
}

func assignedLevel(state State) (int, bool) {
	if state.Climb != nil && state.Climb.AltitudeFt > 0 {
		return state.Climb.AltitudeFt, true
	}
	return 0, false
}

// climbingTo is the level an aircraft is on its way to: the one this position gave
// it, and otherwise the initial one Delivery cleared, which it flies until told
// something else. The level a pilot reported is not one anybody assigned.
func climbingTo(state State) (int, bool) {
	if level, assigned := assignedLevel(state); assigned {
		return level, true
	}
	return state.ClearedAltitudeFt, state.ClearedAltitudeFt > 0
}

// issueLevel assigns a level with the words given, to be read back.
func (m *Module) issueLevel(ctx context.Context, rec *recorder, input contract.Input, level int, text contract.Words, also ...contract.Element) (contract.Outcome, error) {
	climb := Climb{ID: input.TransmissionID(), AltitudeFt: level, Phrase: contract.PhraseOf(text), Issued: input.Since()}
	rec.Add(eventClimbIssued, climbIssued{Climb: climb})
	return rec.instruct(input, contract.CategoryInstruction, text,
		append([]contract.Element{m.levelElement(ctx, input, level)}, also...), readbacks.Arm(climb.ID, input.Since()))
}

// issueAlertLevel assigns a safety alert's resolution: the whole alert is
// said, and the climb alone is what is read back.
func (m *Module) issueAlertLevel(ctx context.Context, rec *recorder, input contract.Input, category contract.TransmissionCategory, level int, climbing bool, spoken contract.Words) (contract.Outcome, error) {
	climb := Climb{ID: input.TransmissionID(), AltitudeFt: level,
		Phrase: contract.PhraseOf(m.levelWords(ctx, input, level, climbing)), Issued: input.Since()}
	rec.Add(eventClimbIssued, climbIssued{Climb: climb})
	return rec.instruct(input, category, spoken,
		[]contract.Element{m.levelElement(ctx, input, level)}, readbacks.Arm(climb.ID, input.Since()))
}

func (m *Module) levelWords(ctx context.Context, input contract.Input, level int, climbing bool) contract.Words {
	field, _ := m.field(ctx, input)
	verb := verbDescend
	if climbing {
		verb = verbClimb
	}
	return address(input.Flight.Callsign, then(assignWords(verb, level, field), "."))
}

// unableTrafficWords refuses a level because of traffic and gives the nearest
// separated one, with the rest to follow.
func (m *Module) unableTrafficWords(ctx context.Context, input contract.Input, wantedFt, givenFt int) contract.Words {
	field, _ := m.field(ctx, input)
	parts := []contract.Words{line("unable_due_traffic",
		"level", spokenAltitude(wantedFt, field.FlightLevel(float64(wantedFt))))}
	if givenFt > 0 {
		parts = append(parts, assignWords(verbClimb, givenFt, field))
	}
	parts = append(parts, line("expect_higher"))
	return address(input.Flight.Callsign, then(joined(", ", parts...), "."))
}

// safetyAlertWords is 2-1-6's traffic alert and what the pilot is advised to do.
func (m *Module) safetyAlertWords(ctx context.Context, input contract.Input, where relative, track contract.Track, level int, climbing bool) contract.Words {
	return address(input.Flight.Callsign, then(m.alertWords(ctx, where, track, level, climbing, input), "."))
}

// alertWords is the alert's words without the callsign or the full stop.
func (m *Module) alertWords(ctx context.Context, where relative, track contract.Track, level int, climbing bool, input contract.Input) contract.Words {
	field, _ := m.field(ctx, input)
	parts := []contract.Words{line("traffic_alert",
		"clock", clockWords(where.Clock),
		"distance", spokenMiles(where.DistanceNM)),
		spokenAltitude(int(track.AltitudeFtMSL/100)*100, field.FlightLevel(track.AltitudeFtMSL))}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	if level > 0 {
		verb := verbDescend
		if climbing {
			verb = verbClimb
		}
		parts = append(parts, line("advise_immediately", "instruction", assignWords(verb, level, field)))
	}
	return joined(", ", parts...)
}

// safetyAlertTurnWords is the alert with a heading as its resolution.
func (m *Module) safetyAlertTurnWords(ctx context.Context, input contract.Input, where relative, track contract.Track, turn Vector) contract.Words {
	return address(input.Flight.Callsign, then(joined(", ",
		m.alertWords(ctx, where, track, 0, false, input),
		line("advise_turn_immediately", "direction", spokenDirection(turn.Turn), "heading", spokenHeading(turn.HeadingDeg))), "."))
}

func levelsIssued(outcome contract.Outcome) []int {
	var out []int
	for _, event := range outcome.Events {
		if event.Kind == eventSeparationUnsaid {
			// The level the aircraft is left with once an unheard one is put back.
			if payload, err := contract.DecodeEvent[separationUnsaid](contract.RoleDeparture, event); err == nil {
				out = append(out, payload.AltitudeFt)
			}
			continue
		}
		if event.Kind != eventClimbIssued {
			continue
		}
		if payload, err := contract.DecodeEvent[climbIssued](contract.RoleDeparture, event); err == nil {
			out = append(out, payload.Climb.AltitudeFt)
		}
	}
	return out
}

// mayResolveTo is a level a safety alert may give: any in this position's
// airspace.
func (m *Module) mayResolveTo(ctx context.Context, input contract.Input, level int, _ bool) bool {
	return m.levelIsMine(ctx, input, level)
}
