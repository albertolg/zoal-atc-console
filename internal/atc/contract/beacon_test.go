package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A code a controller assigns has to be four octal digits and must not be
// reserved: a reserved code would tell every radar in range that an ordinary
// flight is an emergency, a hijacking or a radio failure.
func TestACodeAMayBeIssuedHasToMeanNothingOnItsOwn(t *testing.T) {
	for _, test := range []struct {
		code string
		want bool
	}{
		{"2341", true},
		{"0001", true},
		{"7776", true},
		// A code typed with spaces around it is the same code.
		{" 5632 ", true},

		// Not four digits, so not a code at all.
		{"", false},
		{"234", false},
		{"23415", false},
		{"23-1", false},

		// Not octal: transponder digits run from 0 to 7.
		{"2348", false},
		{"8000", false},
		{"23ab", false},

		// The codes that mean something by themselves.
		{"0000", false}, // no code set
		{"1200", false}, // VFR conspicuity, North America
		{"2000", false}, // entering from a non-radar or oceanic environment
		{"7000", false}, // VFR conspicuity, Europe
		{"7500", false}, // unlawful interference
		{"7600", false}, // radio failure
		{"7700", false}, // emergency
		{"7777", false}, // military interceptor operations
	} {
		assert.Equal(t, test.want, contract.DiscreteCode(test.code), "%q", test.code)
	}
}

// Every reserved code is refused by the check that assigns codes, so the two
// cannot disagree.
func TestNoReservedCodeCouldBeIssuedToAnOrdinaryFlight(t *testing.T) {
	for code := range contract.ReservedCodes {
		assert.False(t, contract.DiscreteCode(code), "%s is reserved and must not be assignable", code)
	}
	assert.NotEmpty(t, contract.ReservedCodes)
}
