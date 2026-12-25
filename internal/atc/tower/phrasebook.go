package tower

import (
	_ "embed"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The sentences Tower says that carry no instruction, and the other ways it
// says them, so a long flight does not hear the same "roger" and "stand by"
// every time. Every value a pilot acts on is said by phraseology.go, and the
// book can neither add a number nor drop one (contract.Phrasebook).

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
