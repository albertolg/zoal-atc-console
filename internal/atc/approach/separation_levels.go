package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// levelIsMine is every level Approach considers: it assigns only on the way
// down toward the field, inside the terminal area it was handed the aircraft
// into.
func (m *Module) levelIsMine() bool { return true }

// previousLevel is the level a resolution would replace, or zero.
func previousLevel(state State) int {
	level, _ := assignedLevel(state)
	return level
}

func assignedLevel(state State) (int, bool) {
	if state.Assigned != nil && state.Assigned.AltitudeFt > 0 {
		return state.Assigned.AltitudeFt, true
	}
	return 0, false
}

func (m *Module) issueLevel(ctx context.Context, rec *recorder, input contract.Input, level int, text contract.Words) (contract.Outcome, error) {
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: level, Phrase: contract.PhraseOf(text), At: input.Since()}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, contract.CategoryInstruction, text,
		[]contract.Element{m.levelElement(ctx, input, level)}, readbacks.Arm(assignment.ID, input.Since()))
}

// issueAlertLevel assigns a level given because of traffic, as a safety alert
// or an ordinary instruction: all of it is said, and the altitude alone is what
// is read back.
func (m *Module) issueAlertLevel(ctx context.Context, rec *recorder, input contract.Input, category contract.TransmissionCategory, level int, climbing bool, spoken contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: level, Phrase: contract.PhraseOf(m.levelWords(ctx, input, level, climbing)), At: input.Since()}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, category, spoken,
		[]contract.Element{m.levelElement(ctx, input, level)}, append(timers, readbacks.Arm(assignment.ID, input.Since()))...)
}

func (m *Module) levelWords(ctx context.Context, input contract.Input, level int, climbing bool) contract.Words {
	verb := verbDescend
	if climbing {
		verb = verbClimb
	}
	return address(input.Flight.Callsign, then(assignWords(verb, level, m.airportFor(ctx, input)), "."))
}

// unableTrafficWords refuses a level because of traffic and gives the nearest
// separated one, with the rest to follow.
func (m *Module) unableTrafficWords(ctx context.Context, input contract.Input, wantedFt, givenFt int) contract.Words {
	parts := []contract.Words{line("unable_due_traffic", "level", spokenAltitude(wantedFt))}
	if givenFt > 0 {
		parts = append(parts, assignWords(verbDescend, givenFt, m.airportFor(ctx, input)))
	}
	parts = append(parts, line("expect_lower"))
	return address(input.Flight.Callsign, then(joined(", ", parts...), "."))
}

// safetyAlertWords is 2-1-6's traffic alert and what the pilot is advised to
// do, with the approach clearance the climb ends.
func (m *Module) safetyAlertWords(ctx context.Context, input contract.Input, where relative, track contract.Track, level int, climbing, cancelling bool) contract.Words {
	parts := []contract.Words{line("traffic_alert",
		"clock", clockWords(where.Clock),
		"distance", spokenMiles(where.DistanceNM)),
		spokenAltitude(int(track.AltitudeFtMSL/100) * 100)}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	if level > 0 {
		verb := verbDescend
		if climbing {
			verb = verbClimb
		}
		parts = append(parts, line("advise_immediately", "instruction", assignWords(verb, level, m.airportFor(ctx, input))))
	}
	if cancelling {
		parts = append(parts, line("cancel_approach"))
	}
	return address(input.Flight.Callsign, then(joined(", ", parts...), "."))
}

func levelsIssued(outcome contract.Outcome) []int {
	var out []int
	for _, event := range outcome.Events {
		if event.Kind == eventUnsaid {
			// The level a decision nobody heard would have replaced.
			if payload, err := contract.DecodeEvent[unsaid](contract.RoleApproach, event); err == nil {
				out = append(out, payload.AltitudeFt)
			}
			continue
		}
		if event.Kind != eventAltitudeIssued {
			continue
		}
		if payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, event); err == nil {
			out = append(out, payload.Assignment.AltitudeFt)
		}
	}
	return out
}

// mayResolveTo is a level a safety alert may give. Only up: nothing in this
// console holds a minimum vectoring altitude, so a descent is not this
// position's to give in a hurry any more than at leisure, and an alert about
// traffic above is given without a level.
func (m *Module) mayResolveTo(_ context.Context, _ contract.Input, _ int, climbing bool) bool {
	return climbing
}
