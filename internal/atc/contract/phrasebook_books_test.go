package contract_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A phrasebook may vary only sentences its role says, so each must appear, up
// to its first placeholder, as a string in the role's own Go source or its
// English messages.
func TestEveryPhrasebookSentenceIsOneItsRoleSays(t *testing.T) {
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	atcRoot := filepath.Dir(filepath.Dir(current))

	for _, role := range controllerPackages {
		t.Run(role, func(t *testing.T) {
			text, err := os.ReadFile(filepath.Join(atcRoot, role, "phrasebook.txt"))
			require.NoError(t, err, "%s keeps its phrasebook beside its phraseology", role)
			book, err := contract.ParsePhrasebook(string(text))
			require.NoError(t, err)
			require.NotEmpty(t, book.Sentences())

			files, err := filepath.Glob(filepath.Join(atcRoot, role, "*.go"))
			require.NoError(t, err)
			var source strings.Builder
			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}
				body, err := os.ReadFile(file)
				require.NoError(t, err)
				source.Write(body)
			}
			// Sentences kept in messages are added as the role's source would
			// quote them.
			if english, err := os.ReadFile(filepath.Join(atcRoot, role, "messages", "en.txt")); err == nil {
				messages, err := contract.ParseMessages(string(english))
				require.NoError(t, err)
				for _, words := range messages {
					source.WriteString(`"` + words + `"`)
				}
			}
			for _, sentence := range book.Sentences() {
				written := sentence
				if before, _, ok := strings.Cut(sentence, "{"); ok {
					written = before
				} else {
					written += `"`
				}
				assert.Contains(t, source.String(), `"`+written, "%s says %q nowhere", role, sentence)
			}
		})
	}
}
