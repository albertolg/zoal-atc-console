package center

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The arrival is read from the clearance once one is given, not chosen again
// from the runway in use, which may have changed since.
func TestTheArrivalClearedIsTheOneEveryLaterQuestionNames(t *testing.T) {
	akdk6k := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "AKDK6K", Runways: []string{"02L", "02R"}}
	akdk2e := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "AKDK2E", Runways: []string{"20L", "20R"}}
	mexa2e := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "MEXA2E", Runways: []string{"20L", "20R"}}
	field := contract.Airport{ICAO: "ZUUU", Procedures: []contract.Procedure{akdk6k, akdk2e, mexa2e}}

	got, ok := clearedArrival(withClearedArrival(context.Background(), "AKDK2E"), field, akdk6k)
	assert.True(t, ok)
	assert.Equal(t, "AKDK2E", got.Ident, "cleared via it, so it is the one flown")

	got, ok = clearedArrival(withClearedArrival(context.Background(), "AKDK6K"), field, akdk6k)
	assert.True(t, ok)
	assert.Equal(t, "AKDK6K", got.Ident)

	_, ok = clearedArrival(withClearedArrival(context.Background(), "MEXA2E"), field, akdk6k)
	assert.False(t, ok, "an arrival from another entry point is a record about some other route")

	_, ok = clearedArrival(withClearedArrival(context.Background(), "BOGUS1A"), field, akdk6k)
	assert.False(t, ok)

	_, ok = clearedArrival(context.Background(), field, akdk6k)
	assert.False(t, ok, "nothing cleared yet: the arrival is still chosen")
}
