package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAFieldThatDoesEverythingOnOneRunwayNamesOne(t *testing.T) {
	for name, tc := range map[string]struct {
		field  contract.FieldRunways
		runway string
		one    bool
	}{
		"no configuration":     {contract.FieldRunways{Runway: "07"}, "07", true},
		"nothing known":        {contract.FieldRunways{}, "", false},
		"one for both":         {contract.FieldRunways{Runway: "07", Landing: []string{"07"}, Departing: []string{"07"}}, "07", true},
		"one each":             {contract.FieldRunways{Runway: "07", Landing: []string{"07"}, Departing: []string{"32"}}, "", false},
		"two for both":         {contract.FieldRunways{Runway: "16L", Landing: []string{"16L", "16R"}, Departing: []string{"16L", "16R"}}, "", false},
		"departures not known": {contract.FieldRunways{Runway: "07", Landing: []string{"07", "32"}}, "07", true},
	} {
		runway, one := tc.field.One()
		assert.Equal(t, tc.one, one, name)
		assert.Equal(t, tc.runway, runway, name)
	}
}
