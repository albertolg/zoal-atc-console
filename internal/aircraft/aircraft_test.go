package aircraft_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestDoc8643PublishesTheWakeCategory(t *testing.T) {
	types := aircraft.Doc8643()
	for designator, want := range map[string]contract.WakeCategory{
		"A339": contract.WakeHeavy, "B77L": contract.WakeHeavy, "A388": contract.WakeSuper,
		"B752": contract.WakeMedium, "DH8D": contract.WakeMedium, "C172": contract.WakeLight,
		"a339": contract.WakeHeavy,
	} {
		got, found := types.WakeCategory(context.Background(), designator)
		assert.True(t, found, designator)
		assert.Equal(t, want, got, designator)
	}
	_, found := types.WakeCategory(context.Background(), "ZZZZ")
	assert.False(t, found, "a designator ICAO does not publish has no category")
	assert.Contains(t, types.Version, "sha256")
}
