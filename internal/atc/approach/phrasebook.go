package approach

import (
	_ "embed"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The sentences Approach says that carry no instruction, and the other ways it
// says them, so a frequency does not sound like a recording. Only those vary:
// every value a pilot acts on is said by phraseology.go, and the book can
// neither add a number nor drop one (contract.Phrasebook).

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
