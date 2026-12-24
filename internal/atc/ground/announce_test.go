package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The aircraft activation chose to tell the frequency through hears the
// announcement, and so does everybody tuned there: on its own when Ground has
// nothing for it, a broadcast naming nobody and wanting nothing back (#1237).
func TestGroundTellsItsFrequencyTheFieldHasTurned(t *testing.T) {
	field := &turningField{runway: "07"}
	h := turningGround(t, field, nil)
	h.World(at("gate12"))

	told, err := h.RunwayChanged(context.Background(), "FAA-COMPLEX 25 to 07", true)
	require.NoError(t, err)
	require.NotNil(t, told.Transmission)
	assert.Equal(t, "attention all aircraft, runway change, runway zero seven now in use.", told.Transmission.Text)
	assert.Equal(t, contract.CategoryBroadcast, told.Transmission.Category)
	assert.False(t, told.Transmission.RequiresReadback)

	notChosen, err := h.RunwayChanged(context.Background(), "FAA-COMPLEX 25 to 07", false)
	require.NoError(t, err)
	assert.Nil(t, notChosen.Transmission, "an aircraft not chosen hears it said to another")
}

// Ground with something to say to the aircraft says the announcement first,
// in the same transmission, which still names it and still wants the
// readback of what it instructs.
func TestGroundSaysTheAnnouncementBeforeTheNewTaxi(t *testing.T) {
	field := &turningField{runway: "25"}
	h := turningGround(t, field, nil)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "gate twelve, ready to taxi")
	require.NoError(t, err)

	field.set("07")
	changed, err := h.RunwayChanged(context.Background(), "FAA-COMPLEX 25 to 07", true)
	require.NoError(t, err)
	require.NotNil(t, changed.Transmission)
	assert.Equal(t, "attention all aircraft, runway change, runway zero seven now in use. "+
		"TEST123, runway change, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
		changed.Transmission.Text)
	assert.True(t, changed.Transmission.RequiresReadback)
	assert.Equal(t, contract.CategoryInstruction, changed.Transmission.Category)
}
