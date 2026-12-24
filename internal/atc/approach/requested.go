package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The approach a pilot asked for by name.
//
// Into Queenstown the pilot asked for "RNAV Zulu approach runway 23" and was
// answered "vectors RNAV Yankee runway two three approach". Only the kind of
// approach was read from the call, and the first of that kind was given; the
// button that says "RNAV Zulu 23" gave the Yankee as well (A89). The letter
// tells two approaches of one kind apart on the chart (AIM 5-4-5), and the
// clearance names the one to be flown (FAA JO 7110.65 4-8-1).

// Requested is an approach the pilot named exactly, kept until they ask for
// another.
type Requested struct {
	Runway string `json:"runway"`
	Ident  string `json:"ident"`
}

// authorisationLacking is an approach this aircraft is not to be put on.
type authorisationLacking struct {
	Runway string `json:"runway,omitempty"`
	Reason string `json:"reason"`
}

// pickNamed is the approach the pilot asked for: the one whose button was
// pressed, or the one of the kind with the letter they said. A letter is
// ignored where no approach of that kind to the runway has one, because there
// is nothing it could tell apart.
func pickNamed(published []contract.Procedure, wanted contract.ApproachKind, letter, ident string) (chosen contract.Procedure, found, named bool) {
	lettered := false
	for _, procedure := range published {
		if ident != "" && procedure.Ident == ident {
			return procedure, true, true
		}
		if letter == "" || (wanted != "" && procedure.Approach != wanted) {
			continue
		}
		have := letterOf(procedure)
		if have == letter {
			return procedure, true, true
		}
		lettered = lettered || have != ""
	}
	if lettered {
		return contract.Procedure{}, false, true
	}
	chosen, found = pick(published, wanted)
	return chosen, found, false
}

// letterOf is the letter in an approach's name, as its word: "Zulu", or empty.
func letterOf(procedure contract.Procedure) string {
	return strings.TrimSpace(strings.TrimPrefix(procedure.SpokenName(), procedure.Approach.Spoken()))
}

// letterSaid is the letter the pilot said, as the word letterOf gives it.
func letterSaid(said string) string {
	said = strings.ToUpper(strings.TrimSpace(said))
	if letter, known := contract.SpelledLetter(said); known {
		said = letter
	}
	if len(said) != 1 || said[0] < 'A' || said[0] > 'Z' {
		return ""
	}
	return contract.SpellOut(said)
}

// inPlay is the approach an arrival is cleared for, is being taken to or is
// expecting, in that order.
func (m *Module) inPlay(ctx context.Context, state State, input contract.Input) (contract.Procedure, string, bool) {
	given := Vectoring{}
	switch {
	case state.Approach != nil:
		given = Vectoring{Runway: state.Approach.Runway, Ident: state.Approach.Ident}
	case state.Vectoring != nil:
		given = *state.Vectoring
	default:
		return m.expectedFor(ctx, state, input, state.Runway)
	}
	if given.Ident == "" {
		return contract.Procedure{}, given.Runway, false
	}
	procedure, found := m.vectoredProcedure(ctx, input, given)
	return procedure, given.Runway, found
}

// expectedFor is expectedApproach for this aircraft: the approach its pilot
// asked for by name, where that is to this runway, and none that needs the
// authorisation they said they do not have.
func (m *Module) expectedFor(ctx context.Context, state State, input contract.Input, runway string) (contract.Procedure, string, bool) {
	procedure, runway, expecting := m.expectedApproach(ctx, input, runway)
	if !expecting {
		return procedure, runway, false
	}
	if asked := state.Requested; asked != nil && sameRunway(asked.Runway, runway) {
		if field, issue := m.field(ctx, input); issue == "" {
			for _, published := range field.Approaches(runway) {
				if published.Ident == asked.Ident {
					return published, runway, true
				}
			}
		}
	}
	if state.Unauthorised && authorisationRequired(procedure) {
		return contract.Procedure{}, runway, false
	}
	return procedure, runway, true
}
