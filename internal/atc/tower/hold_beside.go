package tower

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// The runway beside the one an arrival rolls out on.
//
// Two parallels can be so close that an aircraft clear of one is over the hold line of
// the other. "Advise the aircraft to hold short of a runway ... if required", and not
// before or just after touchdown (FAA JO 7110.65 3-10-9): it is said once, when the
// arrival has slowed.

const (
	// besideKts is slow enough to be told.
	besideKts = 60.0
	// besideAheadMeters is how far ahead the ways off the runway are looked at.
	besideAheadMeters = 1500.0
	// besideParallelDeg is how nearly one way two runways lie to be parallels. A runway
	// that crosses this one has its own rules.
	besideParallelDeg = 15.0
	// besideSayable is how long the words can wait for the channel.
	besideSayable = 20 * time.Second
	// besideReadbackWindow is how long the pilot has to read it back. It is shorter than
	// for a clearance, because the aircraft is off the runway soon.
	besideReadbackWindow = 8 * time.Second
)

// HoldBeside is that instruction, and whether it was said back.
type HoldBeside struct {
	ID     string `json:"id"`
	Runway string `json:"runway"`
	contract.Phrase
	ReadBack bool `json:"readBack,omitempty"`
	// HeardAt is when it had played, and Turns how many turns the pilot had made by then.
	HeardAt time.Time `json:"heardAt,omitzero"`
	Turns   uint64    `json:"turns,omitempty"`
	// Asked is that its readback was asked for, which is done once.
	Asked bool `json:"asked,omitempty"`
}

// besideHeard is that it has played in the cockpit.
type besideHeard struct {
	At    time.Time `json:"at"`
	Turns uint64    `json:"turns,omitempty"`
}

// besideOwed reports it still to be read back here.
func (s *State) besideOwed() bool {
	return s.besideLast() && !s.Beside.ReadBack && s.HandedTo == ""
}

// besideLast reports it the last thing there was to read back, also for a pilot who does
// so after "contact Ground".
func (s *State) besideLast() bool {
	return s.Beside != nil && (s.Clearance == nil || s.Clearance.ReadBack)
}

// holdBeside tells an arrival that has slowed to hold short of the runway beside its own.
// The second return is false where there is none, and where it has been told.
func (m *Module) holdBeside(rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement, meters float64) (contract.Outcome, bool, error) {
	if state.Beside != nil {
		return askBesideReadback(rec, state, input)
	}
	if meters > onTheRunwayMeters || input.World.Ownship.GroundspeedKts > besideKts || !input.OnFrequency() {
		return contract.Outcome{}, false, nil
	}
	runway, found := runwayBeside(surface, on.runway, input.World.Ownship)
	if !found {
		return contract.Outcome{}, false, nil
	}
	words := holdShortWords(input.Flight.Callsign, runway, nil)
	rec.Add(eventHoldBeside, HoldBeside{ID: input.TransmissionID(), Runway: runway, Phrase: contract.PhraseOf(words)})
	out, err := rec.instruct(input, contract.CategoryInstruction, words, holdShort(runway))
	if out.Transmission != nil {
		out.Transmission.StaleAt = input.Since().Add(besideSayable)
	}
	return out, true, err
}

// askBesideReadback asks once for a readback that has not come: "request a readback of
// runway hold short instructions when it is not received" (FAA JO 7110.65 3-10-9).
func askBesideReadback(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	beside := *state.Beside
	if !state.besideOwed() || beside.Asked || beside.HeardAt.IsZero() || !input.OnFrequency() ||
		input.Since().Sub(beside.HeardAt) < besideReadbackWindow || input.PilotIsAnswering(beside.Turns) {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventHoldBesideAsked, struct{}{})
	out, err := rec.instruct(input, contract.CategoryInstruction,
		verifyReadbackWords(input.Flight.Callsign, beside.Words()), holdShort(beside.Runway))
	if out.Transmission != nil {
		out.Transmission.StaleAt = input.Since().Add(besideSayable)
	}
	return out, true, err
}

// runwayBeside is the parallel with a hold line so near one of this runway's, ahead of
// the aircraft, that it cannot stand between the two. It is named by the end the
// aircraft is heading away from, as its own is.
func runwayBeside(surface contract.Surface, own contract.Runway, ownship contract.AircraftState) (string, bool) {
	here, name, nearest := ownship.Position(), "", besideAheadMeters
	for _, line := range surface.Nodes {
		at := line.Position()
		away := at.SurfaceMeters(here)
		if !holdsFor(line, own) || away >= nearest || angleBetween(ownship.HeadingDeg, here.BearingTo(at)) >= 90 {
			continue
		}
		for _, other := range surface.Nodes {
			if other.Kind != contract.SurfaceRunwayHold || own.Designates(other.Runway) ||
				at.SurfaceMeters(other.Position()) >= roomMeters || sideOf(own, at) != sideOf(own, other.Position()) {
				continue
			}
			if runway, known := surface.FindRunway(other.Runway); known {
				if end, parallel := endAlong(runway, ownship.HeadingDeg); parallel {
					name, nearest = end, away
				}
			}
		}
	}
	return name, name != ""
}

// endAlong is the end of a runway an aircraft heading this way would land on, and false
// for a runway that lies across it.
func endAlong(runway contract.Runway, headingDeg float64) (string, bool) {
	if len(runway.Ends) != 2 {
		return "", false
	}
	for i := range runway.Ends {
		from, to := runway.Ends[i].Position(), runway.Ends[1-i].Position()
		if math.Abs(angleBetween(headingDeg, from.BearingTo(to))) <= besideParallelDeg {
			return runway.Ends[i].Ident, true
		}
	}
	return "", false
}

// besideReadback is the arrival saying it back.
func (m *Module) besideReadback(ctx context.Context, rec *recorder, beside HoldBeside, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: beside.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	if beside.ReadBack && (verdict.Result != readback.Incorrect || verdict.Missing) {
		// The whole of it has come back already.
		return rec.Silent("tower_repeated_readback")
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventHoldBesideReadBack, struct{}{})
		return rec.Silent("tower_hold_short_beside_read_back")
	case readback.Incorrect:
		return rec.instruct(input, contract.CategoryInstruction, beside.Words(), holdShort(beside.Runway))
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
}
