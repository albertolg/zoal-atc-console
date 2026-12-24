package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Auckland AC21 asked for the RNAV to 05R and was vectored for it; a call
// carrying only the runway was then cleared for the ILS (A42). The approach
// already agreed for that runway stands.
func TestTheApproachAlreadyAgreedForTheRunwayStands(t *testing.T) {
	published := []contract.Procedure{
		{Kind: contract.ProcedureApproach, Ident: "I05R", Approach: contract.ApproachILS, Runways: []string{"05R"}},
		{Kind: contract.ProcedureApproach, Ident: "R05RE", Approach: contract.ApproachRNAV, Runways: []string{"05R"}},
	}
	vectored := State{Vectoring: &Vectoring{Runway: "05R", Ident: "R05RE"}}
	agreed, found := agreedApproach(vectored, published, "05R")
	require.True(t, found)
	assert.Equal(t, "R05RE", agreed.Ident)

	cleared := State{Approach: &Clearance{Runway: "05R", Ident: "R05RE"}}
	agreed, found = agreedApproach(cleared, published, "05R")
	require.True(t, found)
	assert.Equal(t, "R05RE", agreed.Ident)

	_, found = agreedApproach(vectored, published, "23L")
	assert.False(t, found, "another runway is a new request")
	_, found = agreedApproach(State{}, published, "05R")
	assert.False(t, found)
}
