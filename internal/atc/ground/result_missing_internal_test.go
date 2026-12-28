package ground

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// The taxi said again would send an aircraft on past a newer instruction to stop.
func TestATaxiIsNotSaidAgainOverANewerStop(t *testing.T) {
	assert.False(t, (&State{}).stoppedSince())
	for name, state := range map[string]State{
		"held behind traffic":       {SpacingHeld: "ac21"},
		"held for traffic":          {Held: true},
		"stopped short of a runway": {RouteWatch: RouteWatch{Runway: "07"}},
		"stopped off its route":     {RouteWatch: RouteWatch{HeldSince: time.Unix(1, 0)}},
		"alerted about a runway":    {AlertedRunway: "07"},
		"offered to Tower":          {OfferedToTower: "07"},
		"in an emergency":           {Emergency: true},
	} {
		assert.True(t, state.stoppedSince(), name)
	}
}
