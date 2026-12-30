package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// levelIsMine reports whether Approach may assign a level. It always may: it
// only assigns levels inside the terminal area.
func (m *Module) levelIsMine() bool { return true }

// previousLevel is the level a resolution would replace, or zero.
func previousLevel(state State) int {
	level, _ := assignedLevel(state)
	return level
}

// assignedLevelIs reports the level an aircraft was last given.
func assignedLevelIs(state State, feet int) bool {
	level, known := assignedLevel(state)
	return known && level == feet
}

// assignedLevel is the last level given here: the one in the approach clearance where
// none was given after it.
func assignedLevel(state State) (int, bool) {
	if cleared := state.Approach; cleared != nil && cleared.levelFt() > 0 &&
		(state.Assigned == nil || !state.Assigned.At.After(cleared.At)) {
		return cleared.levelFt(), true
	}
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
	outcome, err := rec.instruct(input, category, spoken,
		[]contract.Element{m.levelElement(ctx, input, level)}, append(timers, readbacks.Arm(assignment.ID, input.Since()))...)
	return contract.Separating(outcome), err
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
			// The level the aircraft is left with once an unheard decision is
			// put back.
			if payload, err := contract.DecodeEvent[unsaid](contract.RoleApproach, event); err == nil {
				out = append(out, payload.AltitudeFt)
			}
			continue
		}
		if event.Kind == eventApproachCleared {
			// The level a clearance sends the aircraft down to is its own from
			// then on, as much as one given alone.
			payload, err := contract.DecodeEvent[approachCleared](contract.RoleApproach, event)
			if feet := payload.Clearance.levelFt(); err == nil && feet > 0 {
				out = append(out, feet)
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

// mayResolveTo reports whether a safety alert may give a level. Only a climb
// may be: no minimum vectoring altitude is checked here, so an alert about
// traffic above is given without a level.
func (m *Module) mayResolveTo(_ context.Context, _ contract.Input, _ int, climbing bool) bool {
	return climbing
}

// The level of an aircraft Tower sent round.
//
// It is told to fly the published missed approach, and climbs to the altitude that
// publishes. Its first vector takes it off that, and an aircraft vectored off a
// published procedure is told the altitude to keep (FAA JO 7110.65 5-6-2). Said
// nothing, it would have no level of this position's: nobody would climb it for
// traffic, and the others would go on reading the one from before its approach.

// levelAfterMissed is the level said with that vector: the altitude its approach is joined
// at or the missed approach climbs to, whichever is higher, or the next thousand feet that
// is separated and nobody's. Where every one is somebody's it is the nearest separated
// one, and where none is separated the altitude of the missed approach, where it is going
// anyway. It is never under needFt, and zero for an aircraft that is not on that missed
// approach or has a level from this position.
func (m *Module) levelAfterMissed(ctx context.Context, state State, input contract.Input, procedure contract.Procedure, joinFt, needFt int) int {
	if _, given := assignedLevel(state); !state.MissedPending || given {
		return 0
	}
	published := missedAltitude(procedure)
	going := m.raisedOver(ctx, input, max(joinFt, published), needFt)
	if going <= 0 || state.Emergency != nil {
		return going
	}
	stays := going
	if published > 0 {
		stays = m.raisedOver(ctx, input, published, needFt)
	}
	if m.otherIsClimbed(ctx, state, input) {
		return stays
	}
	nearest := 0
	for level := going; level <= going+highestWaitFt; level += oppositeBaseFt {
		if level > going && !m.skyAhead(ctx, input, level) {
			break
		}
		if _, lost := m.conflict(ctx, input, level); lost {
			continue
		}
		if !m.levelTaken(ctx, input, level, climbApartNM) {
			return level
		}
		if nearest == 0 {
			nearest = level
		}
	}
	if nearest == 0 {
		return stays
	}
	return nearest
}

// recordMissedLevel puts that altitude in the shared record until this position has
// given the aircraft a level, in place of the one from before its approach or of one
// it never heard.
func (m *Module) recordMissedLevel(ctx context.Context, state State, input contract.Input) {
	if _, given := assignedLevel(state); !state.MissedPending || given || m.levels == nil {
		return
	}
	procedure, _, expecting := m.expectedFor(ctx, state, input, state.Runway)
	if !expecting {
		return
	}
	published := missedAltitude(procedure)
	if standing, known := m.levelOnRecord(ctx, input); !known || standing != published {
		contract.RecordLevel(ctx, m.levels, input, contract.RoleApproach, published, levelLifetime)
	}
}
