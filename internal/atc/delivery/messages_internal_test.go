package delivery

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every language Delivery speaks has every sentence, so a pilot who chose one
// never hears half a transmission in English.
func TestDeliverySpeaksEveryLanguageWhole(t *testing.T) {
	for _, language := range contract.Languages {
		assert.Empty(t, messages.Missing(language), "%s is missing sentences", language)
		assert.True(t, messages.Speaks(language), "%s", language)
	}
}

// Every sentence is one Delivery can say in every language: built from the
// messages with its placeholders filled, none is left with a brace in it.
func TestEverySentenceFillsInEveryLanguage(t *testing.T) {
	for _, key := range messages.Keys() {
		for _, language := range contract.Languages {
			var args []string
			for _, name := range []string{"digits", "level", "code", "name", "frequency", "destination",
				"position", "place", "identifier", "departure", "runway", "time", "advise", "minutes",
				"letter", "declaration", "words", "element", "clearance", "feet", "route"} {
				args = append(args, name, "x")
			}
			assert.NotContains(t, messages.Say(language, key, args...), "{", "%s %s", language, key)
		}
	}
}
