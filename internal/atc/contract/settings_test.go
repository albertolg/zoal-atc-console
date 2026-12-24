package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The open tier of answering is the one place the model's words reach a radio,
// and off is the console as it was before that tier existed, byte for byte. So
// the console that was never told anything has to read every switch as off
// rather than failing.
func TestASwitchNobodySetIsOff(t *testing.T) {
	for _, setting := range []string{contract.SettingOpenLookups, contract.SettingPilotsHearPilots} {
		t.Run(setting, func(t *testing.T) {
			var unset contract.FixedSettings

			enabled, err := unset.Enabled(context.Background(), setting, contract.RoleCenter)
			assert.NoError(t, err, "a console started with nothing set is still a console")
			assert.False(t, enabled, "off is off until an operator turns it on")

			// The same for a console that set the other switches.
			set := contract.FixedSettings{contract.SettingOpenLookups: true}
			enabled, err = set.Enabled(context.Background(), setting, contract.RoleCenter)
			assert.NoError(t, err)
			assert.Equal(t, setting == contract.SettingOpenLookups, enabled)
		})
	}

	// A setting is the same for every role: one switch, one console.
	settings := contract.FixedSettings{contract.SettingPilotsHearPilots: true}
	for _, role := range []contract.Role{
		contract.RoleDelivery, contract.RoleGround, contract.RoleTower,
		contract.RoleDeparture, contract.RoleApproach, contract.RoleCenter, contract.RoleOceanic,
	} {
		enabled, err := settings.Enabled(context.Background(), contract.SettingPilotsHearPilots, role)
		assert.NoError(t, err)
		assert.True(t, enabled, "the operator turned this on for the console, not for a position")
	}
}
