package departure

import (
	_ "embed"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The sentences Departure says that carry no instruction, and the other ways it
// says them. A long flight hears "roger", "stand by" and "contact" dozens of
// times, and a frequency where every one of them is the same four words
// sounds like a recording. Only those vary: every value a pilot acts on is
// said in the state's own words by phraseology.go, and the book can neither
// add a number nor drop one (contract.Phrasebook).

//go:embed phrasebook.txt
var phrasebookText string

var phrasebook = contract.MustPhrasebook(phrasebookText)

// phrased is the outcome with its transmission said one of the book's ways,
// where this position is configured to vary its phrasing.
func (m *Module) phrased(input contract.Input, outcome contract.Outcome) contract.Outcome {
	if !m.varied {
		return outcome
	}
	return phrasebook.Said(input, outcome)
}
