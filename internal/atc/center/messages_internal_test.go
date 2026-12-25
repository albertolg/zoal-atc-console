package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every language Center speaks has every sentence, so no transmission falls
// back to English part way through.
func TestEveryLanguageIsWhole(t *testing.T) {
	for _, language := range contract.Languages {
		assert.Empty(t, messages.Missing(language), "%s is missing sentences", language)
	}
}

// Every placeholder is filled in every language, so no sentence is left with a
// brace in it.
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
