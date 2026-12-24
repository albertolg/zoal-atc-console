package fleet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// pool is a transponder-code pool that answers as it is told.
type pool struct {
	code     string
	assigned bool
	err      error
	asked    []string
}

func (p *pool) Assign(_ context.Context, flightID, preferred string) (string, bool, error) {
	p.asked = append(p.asked, flightID+"@"+preferred)
	return p.code, p.assigned, p.err
}

func (p *pool) Release(context.Context, string, string) error { return nil }

var _ contract.BeaconCodes = (*pool)(nil)

func quietSpawner(codes contract.BeaconCodes) *spawner {
	return &spawner{codes: codes, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// Every airborne capture squawked 1200, the VFR code, for its whole flight: it
// flew from somewhere, and nobody here would ever clear it. It squawks the
// code the shared pool gives its flight, the pool Delivery clears from.
func TestAFlightCaughtAloftSquawksACodeFromThePool(t *testing.T) {
	codes := &pool{code: "4412", assigned: true}
	got := quietSpawner(codes).squawk(t.Context(), "ai:tt:5415:20261128")
	assert.Equal(t, 4412, got, "the digits the transponder is set to")
	assert.Len(t, codes.asked, 1)
	assert.Contains(t, codes.asked[0], "ai:tt:5415:20261128@", "asked under the flight's own ID")
}

// A pool that cannot be reached still leaves the aircraft on a discrete code,
// as Delivery does; one with nothing left leaves it on 1200 rather than on a
// code somebody else holds.
func TestAFlightCaughtAloftWhenThePoolCannotGiveACode(t *testing.T) {
	derived := quietSpawner(&pool{err: errors.New("redis down")}).squawk(t.Context(), "ai:tt:1:20261128")
	assert.True(t, contract.DiscreteCode(fmt.Sprintf("%04d", derived)), "%04d", derived)
	assert.Equal(t, codeValue(derivedSquawk("ai:tt:1:20261128")), derived)

	assert.Equal(t, 1200, quietSpawner(&pool{}).squawk(t.Context(), "ai:tt:1:20261128"))
}

// The derived code is one a flight may be given: four octal digits, and never
// a code that means something by itself, across a whole day's flight IDs.
func TestADerivedSquawkIsAlwaysADiscreteCode(t *testing.T) {
	for id := range 20000 {
		flightID := "ai:tt:" + strconv.Itoa(id) + ":20261128"
		code := derivedSquawk(flightID)
		assert.True(t, contract.DiscreteCode(code), "%s gave %s", flightID, code)
	}
	assert.Equal(t, derivedSquawk("ai:tt:7:20261128"), derivedSquawk("ai:tt:7:20261128"), "stable for a flight")
}
