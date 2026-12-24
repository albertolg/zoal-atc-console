//go:build model

package answer_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// The explanation prompt against the model that will actually hear it. What is
// asserted is the key chosen; never the confidence or the provider's prose.
func TestNextStepCorpusAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, perCase)
	t.Logf("corpus %s against %s, prompt %s",
		ExplainCorpusVersion, name, answer.ExplainPromptVersion)

	for _, this := range nextStepCorpus {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			asked := &live{provider: provider}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			found, err := answer.Explain(ctx, answer.ExplainRequest{
				Model: asked, Role: this.Role, Options: this.Options,
				Said: this.Said, Wanted: this.Wanted, Situation: this.Situation,
				ID: "corpus-" + this.Name,
			})
			assert.NoError(t, err)
			assert.Equal(t, this.Want, found.Key, "%s\nmodel said: %s", this.Why, asked.last)
			t.Logf("%s in %s", found.Key, asked.latency.Round(time.Millisecond))
		})
	}
}
