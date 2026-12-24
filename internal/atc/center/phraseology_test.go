package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A published name is written the way the source data abbreviates it, and said
// the way a controller calls the position. Out of Toronto the aircraft was told
// to contact "Montreal Arr Approach", which is two positions and neither one.
func TestAPublishedNameIsSaidAsThePositionIsCalled(t *testing.T) {
	for published, spoken := range map[string]string{
		"MONTREAL ARR":         "Montreal Arrival",
		"TORONTO CTR":          "Toronto Center",
		"Toronto Terminal APP": "Toronto Terminal",
		"OTTAWA TERMINAL":      "Ottawa Terminal",
		"MONTREAL":             "Montreal Approach",
	} {
		station := contract.StationView{Role: contract.RoleApproach, Name: published}
		assert.Equal(t, spoken, spokenPosition(station), published)
	}
}
