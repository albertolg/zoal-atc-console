package scenario

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Runways is an in-memory runway authority: the same compare-and-set the Redis
// one implements, so a scenario exercises a controller's policy rather than a
// store.
type Runways struct {
	mu    sync.Mutex
	holds map[string]contract.RunwayHold
}

// NewRunways is an authority with every runway free.
func NewRunways() *Runways {
	return &Runways{holds: map[string]contract.RunwayHold{}}
}

// Hold takes a runway for a flight, or answers who has it already.
func (r *Runways) Hold(_ context.Context, hold contract.RunwayHold) (contract.RunwayHold, bool, error) {
	if err := hold.Validate(); err != nil {
		return contract.RunwayHold{}, false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if standing, held := r.holds[hold.Key()]; held && standing.FlightID != hold.FlightID {
		return standing, false, nil
	}
	r.holds[hold.Key()] = hold
	return hold, true, nil
}

// Release gives a runway back, where this flight is the one holding it.
func (r *Runways) Release(_ context.Context, facility, runway, flightID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := (&contract.RunwayHold{Facility: facility, Runway: runway}).Key()
	if standing, held := r.holds[key]; held && standing.FlightID == flightID {
		delete(r.holds, key)
	}
	return nil
}

// Held is what a test set up or expects to find on a piece of pavement.
func (r *Runways) Held(facility, runway string) (contract.RunwayHold, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	standing, held := r.holds[(&contract.RunwayHold{Facility: facility, Runway: runway}).Key()]
	return standing, held
}

// Give puts one of Ottawa's runways in somebody's hands before the scenario
// starts.
func (r *Runways) Give(flightID, runway, purpose string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	hold := contract.RunwayHold{
		Facility: "CYOW", Runway: runway, FlightID: flightID,
		Purpose: purpose, Until: time.Now().Add(time.Hour),
	}
	r.holds[hold.Key()] = hold
}

// RequireCrossing has the pilot call Tower at Ottawa's hold line for 14, and
// requires Tower to clear the crossing in its own words and take the runway for
// it.
func RequireCrossing(t testing.TB, tower *Harness, runways *Runways) {
	t.Helper()
	crossing, err := tower.Pilot(context.Background(), "tower, test one two three, holding short one four")
	require.NoError(t, err)
	require.NotNil(t, crossing.Transmission)
	assert.Equal(t, contract.RoleTower, crossing.Transmission.Role)
	assert.Equal(t, "TEST123, cross runway one four.", crossing.Transmission.Text)

	standing, held := runways.Held("CYOW", "14/32")
	require.True(t, held, "the pavement is taken by the position that owns it")
	assert.Equal(t, "crossing", standing.Purpose)
}
