package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A published name is written with the source data's abbreviations and said as
// a controller calls the position, without naming its kind twice.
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
