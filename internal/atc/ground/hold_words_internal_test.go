package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At Hanoi the hold went out as "traffic on V" (G66).
func TestAHoldForTrafficNamesTheTaxiwayPhonetically(t *testing.T) {
	assert.Equal(t, "AC21, hold position, traffic on Victor.", holdForTrafficWords("AC21", "V").In(contract.LanguageEnglish))
	assert.Equal(t, "AC21, hold position, traffic on Whiskey two.", holdForTrafficWords("AC21", "W2").In(contract.LanguageEnglish))
	assert.Equal(t, "AC21, hold position, traffic.", holdForTrafficWords("AC21", "").In(contract.LanguageEnglish))
}
