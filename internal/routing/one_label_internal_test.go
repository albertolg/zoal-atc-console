package routing

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// ohare publishes three Ground positions under one label (apt.dat 1053), and
// two Clearance positions that its labels do tell apart.
type ohare struct{}

func (*ohare) Airport(context.Context, string) (*navdata.Airport, bool, error) {
	return &navdata.Airport{ICAO: "KORD", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, Frequencies: []navdata.Frequency{
		{Hz: 121_675_000, Name: "GND"}, {Hz: 121_750_000, Name: "GND"}, {Hz: 121_900_000, Name: "GND"},
		{Hz: 119_250_000, Name: "CLNC DEL NORTH"}, {Hz: 121_600_000, Name: "CLNC DEL SOUTH"},
	}}, true, nil
}

func (*ohare) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	return []navdata.PublishedStation{
		{Airport: "KORD", Role: contract.RoleGround, FrequencyHz: 121_675_000, Name: "O'Hare Ground"},
		{Airport: "KORD", Role: contract.RoleGround, FrequencyHz: 121_750_000, Name: "O'Hare Ground"},
		{Airport: "KORD", Role: contract.RoleGround, FrequencyHz: 121_900_000, Name: "O'Hare Ground"},
		{Airport: "KORD", Role: contract.RoleDelivery, FrequencyHz: 119_250_000, Name: "O'Hare Clearance"},
		{Airport: "KORD", Role: contract.RoleDelivery, FrequencyHz: 121_600_000, Name: "O'Hare Clearance"},
	}, nil
}

// talk is a load by channel: how busy each was, and nobody waiting.
type talk struct {
	busy map[contract.FrequencyHz]float64
	fail bool
}

func (t *talk) Busy(_ context.Context, channel contract.FrequencyHz, _ frequency.Site, _ time.Duration, _ time.Time) (float64, error) {
	if t.fail {
		return 0, errors.New("unreachable")
	}
	return t.busy[channel], nil
}

func (t *talk) WaitedFor(context.Context, contract.FrequencyHz, frequency.Site, time.Duration, time.Time) (time.Duration, int, error) {
	return 0, 0, nil
}

// At a simulated O'Hare all three Ground positions were open and every aircraft
// was still named to 121.675.
func TestPositionsNothingTellsApartShareTheTalking(t *testing.T) {
	ctx := context.Background()
	load := &talk{busy: map[contract.FrequencyHz]float64{121_675_000: 0.9, 121_750_000: 0.4, 121_900_000: 0.1}}
	// A staffing record that cannot be read leaves every position open.
	d := &Directory{published: &ohare{}, fields: &ohare{}, staffing: &memoryStaffing{fail: true}, load: load,
		now: func() time.Time { return noon }}
	atTheGate := contract.AircraftState{LatitudeDeg: 41.975, LongitudeDeg: -87.90, OnGround: true}

	ground, found, err := d.Working(ctx, contract.SectorQuery{Facility: "KORD", Role: contract.RoleGround, At: atTheGate})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, contract.FrequencyHz(121_900_000), ground.FrequencyHz, "the quietest of the three")

	// Labels that differ are for the model to read. With none here, or an
	// aircraft too far out to ask about, they say nothing either.
	load.busy[119_250_000] = 0.5
	clearance, found, err := d.Working(ctx, contract.SectorQuery{Facility: "KORD", Role: contract.RoleDelivery, At: atTheGate})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, contract.FrequencyHz(121_600_000), clearance.FrequencyHz)

	load.fail = true
	ground, _, err = d.Working(ctx, contract.SectorQuery{Facility: "KORD", Role: contract.RoleGround, At: atTheGate})
	require.NoError(t, err)
	assert.Equal(t, contract.FrequencyHz(121_675_000), ground.FrequencyHz, "a load that cannot be read names the first")
}

// Of equals it is the first published, and only the open ones are looked at.
func TestTheQuietestIsTheFirstOfEquals(t *testing.T) {
	open := []contract.StationView{{ID: "KORD_GND", FrequencyHz: 121_675_000}, {ID: "KORD_GND_2", FrequencyHz: 121_750_000}}
	d := &Directory{load: &talk{busy: map[contract.FrequencyHz]float64{}}, now: func() time.Time { return noon }}
	assert.Equal(t, open[0], d.quietest(context.Background(), navdata.Airport{}, open))
}
