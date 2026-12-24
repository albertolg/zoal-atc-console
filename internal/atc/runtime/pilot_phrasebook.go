package runtime

import (
	_ "embed"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

//go:embed pilot_phrasebook.txt
var pilotPhrases string

var pilotBook = func() contract.Phrasebook {
	book, err := contract.ParsePhrasebook(pilotPhrases)
	if err != nil {
		panic(err)
	}
	return book
}()

// Vary the sentence sent to the cockpit using the menu event's ID, so a retry
// republishes the same wording. The selection key and slots stay with the role.
func varyPilotItem(seed string, item contract.MenuItem) contract.MenuItem {
	seed += ":" + item.Key
	if item.Readback {
		if first, rest, ok := strings.Cut(item.Sentence, ", "); ok {
			item.Sentence = pilotBook.VaryWords(seed, first) + ", " + rest
		}
	} else if station, _, ok := strings.Cut(item.Sentence, ", "); ok {
		item.Sentence = pilotBook.Vary(seed, station, item.Sentence)
	}
	for i, option := range item.Options {
		item.Options[i] = varyPilotItem(seed, option)
	}
	return item
}
