package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// atc.dat writes a channel in ten kilohertz, which cannot say the last digit of
// a 25 kHz channel: 12402 is 124.025, not 124.020. Toronto Centre was handed
// to a pilot as "one two four point zero two", a channel no radio tunes.
func TestTenKilohertzEndingInTwoOrSevenIsTheQuarterChannel(t *testing.T) {
	facilities := navdata.ParseFacilities(`CONTROLLER
NAME TORONTO
FACILITY_ID CZYZ
ROLE ctr
FREQ 11970
FREQ 12402
FREQ 12407
FREQ 13247
FREQ 12045
CONTROLLER_END
`)
	require.Len(t, facilities, 1)
	assert.Equal(t, []contract.FrequencyHz{
		119_700_000, 124_025_000, 124_075_000, 132_475_000, 120_450_000,
	}, facilities[0].Frequencies)
}
