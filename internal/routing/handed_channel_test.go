package routing_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handedOn is a record that also knows the channel the handoff named.
type handedOn struct {
	handoffs
	channel contract.FrequencyHz
}

func (h *handedOn) HandedContact(context.Context, string) (string, contract.FrequencyHz, error) {
	return h.handed, h.channel, nil
}

// Out of Wuhan, "contact Kunming Center one one eight point niner five" was read
// back on Wuhan's 118.90, which the next centre publishes too, and the next
// centre answered "radar contact". A pilot is with the position they were
// handed to once they call on the channel they were given; until then they are
// with whoever has been working them.
func TestAPilotIsWithTheHandedPositionOnlyOnTheChannelTheyWereGiven(t *testing.T) {
	d := seoul(t)
	inbound := at(37.372, 127.422, 22514)
	record := handoffs{handed: "RKSS_APP", worked: []string{"RKSI_APP_2"}}

	still, found, err := d.Calling(context.Background(), &handedOn{record, 119100000},
		"flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSI_APP_2", still.ID, "told 119.10, still calling on 119.75: the position working them")

	arrived, found, err := d.Calling(context.Background(), &handedOn{record, 119750000},
		"flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSS", arrived.Facility, "on the channel they were given: the position they were sent to")

	unknown, found, err := d.Calling(context.Background(), &record, "flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSS", unknown.Facility, "a record with no channel places the handed position as before")
}
