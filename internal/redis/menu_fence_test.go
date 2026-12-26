package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Menus reach the cockpit through any console and in any order. The cockpit
// ends up with the newest, is not sent one it already has, and always gets one
// it asked for.
func TestACockpitIsSentOnlyMenusThatAreNewToIt(t *testing.T) {
	first, second := redisClients(t)
	consoles := []*redisstore.MenuFenceStore{redisstore.NewMenuFenceStore(first), redisstore.NewMenuFenceStore(second)}
	start := time.Now()
	menu := func(after time.Duration, offers string) atcruntime.MenuEvent {
		return atcruntime.MenuEvent{
			FlightID: "flight-1", Role: contract.RoleGround, FrequencyHz: 121900000,
			At: start.Add(after), Fingerprint: offers,
		}
	}
	wanted := menu(4*time.Second, "taxi")
	wanted.Wanted = true
	heard := menu(4500*time.Millisecond, "taxi")
	heard.Heard = 7
	otherRole := menu(0, "taxi")
	otherRole.Role = contract.RoleTower
	otherChannel := menu(0, "taxi")
	otherChannel.FrequencyHz = 121700000
	otherFlight := menu(0, "taxi")
	otherFlight.FlightID = "flight-2"

	for i, step := range []struct {
		menu atcruntime.MenuEvent
		sent bool
		why  string
	}{
		{menu(time.Second, "taxi"), true, "the first there is"},
		{menu(0, "pushback"), false, "decided before the one it has"},
		{menu(3*time.Second, "taxi"), false, "offering what it already offers"},
		{menu(2*time.Second, "pushback"), false, "older than one withheld as unchanged, so still out of date"},
		{wanted, true, "asked for, so sent though unchanged"},
		{heard, true, "after something was heard, so sent though unchanged"},
		{menu(5*time.Second, "pushback"), true, "a new offer"},
		{menu(6*time.Second, "taxi"), true, "changed back is changed"},
		{menu(7*time.Second, ""), true, "nothing to compare"},
		{menu(8*time.Second, ""), true, "nor is no fingerprint the same as no fingerprint"},
		{otherRole, true, "another position's slot is its own"},
		{otherChannel, true, "and another channel's"},
		{otherFlight, true, "and another flight's"},
	} {
		sent, err := consoles[i%2].Send(t.Context(), step.menu)
		require.NoError(t, err)
		assert.Equal(t, step.sent, sent, step.why)
	}
}
