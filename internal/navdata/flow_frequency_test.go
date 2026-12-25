package navdata_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Montreal's flows as its apt.dat writes them: each runway use names the
// departure frequency for it, 06 on 124.65 and 24 on 120.425.
func TestARunwayUseKeepsItsDepartureFrequency(t *testing.T) {
	field := strings.Replace(smallField, "1300 45.0025", `1000 06 Runways
1001 CTST 330 150 15
1110 07 124650 arrivals heavy|jets 000000 000000
1110 07 124650 departures heavy|jets 000000 057057
1000 24 Runways
1001 CTST 150 330 15
1110 25 120425 departures heavy|jets 000000 237237
1300 45.0025`, 1)
	airport := parseField(t, field)
	require.Len(t, airport.Flows, 2)
	assert.Equal(t, contract.FrequencyHz(124650000), airport.Flows[0].Runways[1].FrequencyHz)
	assert.Equal(t, []string{"departures"}, airport.Flows[0].Runways[1].Operations)
	assert.Equal(t, contract.FrequencyHz(120425000), airport.Flows[1].Runways[0].FrequencyHz)
}

// A flow with several wind rules is used in any of them.
func TestAFlowKeepsEveryWindRule(t *testing.T) {
	airport := parseField(t, strings.Replace(smallField, "1300 45.0025", `1000 Westerly flow
1001 CTST 000 359 4
1001 CTST 161 339 99
1110 25 120425 departures heavy|jets 000000 237237
1300 45.0025`, 1))
	require.Len(t, airport.Flows, 1)
	assert.Equal(t, []navdata.FlowWind{{FromDeg: 0, ToDeg: 359, MaxKts: 4}, {FromDeg: 161, ToDeg: 339, MaxKts: 99}},
		airport.Flows[0].Winds)
}
