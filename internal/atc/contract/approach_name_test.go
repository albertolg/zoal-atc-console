package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Winnipeg ACA4418 was "cleared RNAV runway one eight approach" from
// EBLUN, and CYWG publishes two: RNAV (GNSS) Y and Z, from different fixes.
// The letter is part of the procedure's name.
func TestAnApproachIsNamedWithItsLetter(t *testing.T) {
	for ident, want := range map[string]string{
		"R18-Z": "RNAV Zulu",
		"R18-Y": "RNAV Yankee",
		"R05RE": "RNAV Echo",
		"I05R":  "ILS",
		"R25":   "RNAV",
	} {
		kind := contract.ApproachRNAV
		if ident[0] == 'I' {
			kind = contract.ApproachILS
		}
		assert.Equal(t, want, (&contract.Procedure{Ident: ident, Approach: kind}).SpokenName(), ident)
	}
	assert.Empty(t, (&contract.Procedure{Ident: "X18-Z", Approach: contract.ApproachOther}).SpokenName(),
		"a kind this console cannot say is left to the caller")
}

// Every published approach this console knows is named, because a clearance
// that does not say what kind of approach it is leaves the pilot to fly a
// guess. The one it does not know is left unnamed rather than called
// something: "ApproachOther" is a published approach whose letter this console
// cannot read, and an invented kind spoken on a frequency is worse than the
// stand-by the rule asks for.
func TestEveryPublishedApproachIsNamedAndAnUnknownOneIsNot(t *testing.T) {
	for _, test := range []struct {
		kind contract.ApproachKind
		want string
	}{
		{contract.ApproachILS, "ILS"},
		{contract.ApproachLocaliser, "localizer"},
		// A backcourse is not a localizer: it is flown from the other end of
		// the same ground facility, and saying "localizer" would send the
		// pilot to intercept it from the front.
		{contract.ApproachBackcourse, "localizer backcourse"},
		{contract.ApproachLDA, "LDA"},
		{contract.ApproachRNAV, "RNAV"},
		{contract.ApproachGPS, "GPS"},
		{contract.ApproachGLS, "GLS"},
		{contract.ApproachVOR, "VOR"},
		{contract.ApproachVORDME, "VOR DME"},
		{contract.ApproachNDB, "NDB"},
		{contract.ApproachNDBDME, "NDB DME"},
		{contract.ApproachSDF, "SDF"},
		{contract.ApproachMLS, "MLS"},
		{contract.ApproachIGS, "IGS"},
		{contract.ApproachTACAN, "TACAN"},
		{contract.ApproachOther, ""},
		{contract.ApproachKind("cat iii"), ""},
		{contract.ApproachKind(""), ""},
	} {
		t.Run(string(test.kind), func(t *testing.T) {
			approach := &contract.Procedure{Ident: "R18", Approach: test.kind}
			assert.Equal(t, test.want, approach.SpokenName())
		})
	}
}
