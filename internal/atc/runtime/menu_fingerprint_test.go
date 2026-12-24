package runtime

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A fingerprint is what a position offered: the same calls give the same one
// (publishMenu takes it before the pilot's words are varied for the input),
// and another position or another call gives another.
func TestAMenuFingerprintIsTheOfferNotItsWording(t *testing.T) {
	offer := func() contract.Menu {
		return contract.Menu{Items: []contract.MenuItem{
			{Key: "request_higher", Label: "Request higher", Sentence: "Shannon Control, TEST123, request higher"},
			{Key: "radio_check", Label: "Radio check", Sentence: "Shannon Control, TEST123, radio check"},
		}}
	}
	first := menuFingerprint("EISN_CTR", offer())
	assert.Equal(t, first, menuFingerprint("EISN_CTR", offer()))

	assert.NotEqual(t, first, menuFingerprint("EGPX_CTR", offer()), "another position")
	changed := offer()
	changed.Items = changed.Items[:1]
	assert.NotEqual(t, first, menuFingerprint("EISN_CTR", changed), "another offer")
}
