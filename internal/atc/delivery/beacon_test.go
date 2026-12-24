package delivery

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestTheDerivedCodeIsStableForOneFlight(t *testing.T) {
	// The derivation is where the pool starts looking rather than the answer,
	// and it still has to be stable: it is what returns a flight to a familiar
	// code after a restart, and what keeps two consoles from contending on one
	// candidate.
	first := derivedCode("aca123-session-7")
	assert.Equal(t, first, derivedCode("aca123-session-7"),
		"a reissued clearance must not start looking somewhere else")
	assert.NotEqual(t, first, derivedCode("aca124-session-7"))
}

func TestTheDerivedCodeIsFourOctalDigitsAndNeverReserved(t *testing.T) {
	for _, flight := range []string{"", "a", "flight-1", "GABCD", "N123AB-2026-08-28T12:00:00Z"} {
		code := derivedCode(flight)
		assert.Len(t, code, 4, "code for %q", flight)
		for _, digit := range code {
			assert.True(t, digit >= '0' && digit <= '7', "%q is not an octal code", code)
		}
		assert.False(t, contract.ReservedCodes[code], "%q means something on its own", code)
	}
}

// A derivation that lands on a reserved code has to move off it, so this finds
// a flight whose first hash is one of them and checks what it actually gets.
func TestADerivationLandingOnAReservedCodeMovesOff(t *testing.T) {
	seed, wanted := "", ""
	for attempt := 0; attempt < 100000 && seed == ""; attempt++ {
		candidate := "flight-" + strconv.Itoa(attempt)
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(candidate))
		code := fmt.Sprintf("%04o", hash.Sum64()%4096)
		if contract.ReservedCodes[code] {
			seed, wanted = candidate, code
		}
	}
	require.NotEmpty(t, seed, "no flight identity derives a reserved code, so nothing tests the step over one")

	code := derivedCode(seed)
	assert.NotEqual(t, wanted, code)
	assert.False(t, contract.ReservedCodes[code])
	assert.Equal(t, code, derivedCode(seed), "and it is still the same answer every time")
}
