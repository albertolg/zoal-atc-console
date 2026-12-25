package delivery

import (
	_ "embed"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Alternative wordings for the sentences Delivery says that carry no
// instruction, such as "roger" and "stand by", so that a frequency does not
// sound like a recording. Every value a pilot acts on is worded by
// phraseology.go, and the book can neither add a number nor drop one
// (contract.Phrasebook).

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
