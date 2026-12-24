package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An approach clearance carries what it instructed as data: the procedure
// by its CIFP ident and the runway (docs/architecture/traffic.md, "Uplink
// elements").
func TestAnApproachClearanceCarriesItsElement(t *testing.T) {
	h := arriving(t, judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "07"}})

	result, err := h.Pilot(context.Background(), "request the ILS runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, []contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I07", Runway: "07"}},
		result.Transmission.Elements)
}
