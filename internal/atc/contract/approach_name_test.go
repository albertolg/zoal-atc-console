package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A field may publish two approaches of one kind to a runway, such as RNAV Y
// and Z, so the letter is part of the name.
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

// Every kind of approach this console knows is named, and one it cannot read is
// left unnamed rather than given an invented kind.
func TestEveryPublishedApproachIsNamedAndAnUnknownOneIsNot(t *testing.T) {
	for _, test := range []struct {
		kind contract.ApproachKind
		want string
	}{
		{contract.ApproachILS, "ILS"},
		{contract.ApproachLocaliser, "localizer"},
		// A backcourse is not a localizer: it is flown from the other end of
		// the same ground facility.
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
