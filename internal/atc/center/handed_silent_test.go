package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Montreal, Center handed AC4552 to Montreal Arrival on 118.9 and the
// pilot went. The centre's published block lists 118.9 too, so the world
// changes after that still reached Center addressed on the channel the pilot
// was now on — and Center went on working them there, over Approach: two
// traffic alerts with resolutions, one of them "descend and maintain one
// thousand immediately" to an aircraft Approach had at three thousand on the
// ILS. A position that sent an aircraft to another frequency has given it
// away, and says nothing more on that frequency.
func TestACentreSaysNothingOnTheChannelItHandedTheAircraftTo(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	handed := handedToApproach(t, h)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Terminal")

	// The pilot changes, and the centre is still addressed on the new channel.
	const terminal = contract.FrequencyHz(119700000)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: terminal})
	h.Tune(terminal)
	for i := range 3 {
		h.Advance(time.Minute).World(participant(near(36-float64(i)*2, 14000), "conflict", 180, 4, 14000, 0, 300))
		result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission, "Center spoke on the terminal's frequency: %+v", result.Transmission)
	}
}
