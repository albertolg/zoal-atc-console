package departure

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every language Departure speaks has every sentence, so a pilot who chose one
// never hears half a transmission in English.
func TestEveryLanguageIsWhole(t *testing.T) {
	for _, language := range contract.Languages {
		assert.Empty(t, messages.Missing(language), "%s is missing sentences", language)
	}
}

// Every sentence fills in every language: none is left with a brace in it.
func TestEverySentenceFillsInEveryLanguage(t *testing.T) {
	for _, key := range messages.Keys() {
		var args []string
		for _, name := range messages.Placeholders(key) {
			args = append(args, name, "x")
		}
		for _, language := range contract.Languages {
			assert.NotContains(t, messages.Say(language, key, args...), "{", "%s %s", language, key)
		}
	}
}
