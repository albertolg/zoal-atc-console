//go:build explore

package exploration_test

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/exploration"
)

// The departure of TestConsoleDepartureHasNoDeadEnds meets nobody, so its crossing is never
// refused. Here another aircraft stands on 14 when it gets there, for as long as the search
// likes, and Tower gives the way beyond back and asks for it again (#1693).
func TestConsoleCrossingRefusedHasNoDeadEnds(t *testing.T) {
	console := departureConsole()
	busy := onGround("hold14")
	other := at("on1432").Ownship
	busy.Tracks = []contract.Track{{
		ID: "other", Callsign: "OTHER", Class: contract.TrackNonParticipant, Actor: contract.ActorAircraft,
		Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise, ObservedAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		LatitudeDeg: other.LatitudeDeg, LongitudeDeg: other.LongitudeDeg, OnGround: true, Motion: contract.MotionMoving, GroundspeedKts: 20,
	}}
	places := map[string]exploration.Place{}
	for name, place := range console.Places {
		places[name] = place
	}
	free := places["hold14"]
	places["hold14"] = exploration.Place{World: busy, Next: []exploration.Move{{To: "hold14 free"}}}
	places["hold14 free"] = free
	console.Places = places

	// Positions here answer each other in one step, so a question is never seen open. Ground
	// having its number is that it was asked and answered. Lost messages are
	// TestALostMessageNeverClearsACrossingWithoutTheWayBeyond.
	var back, again atomic.Bool
	flown(t, console, []leg{
		{"clearance", func(v exploration.View) bool { return v.Tuned == "CYOW_GND" }, nil},
		{"taxi", func(v exploration.View) bool { return v.Tuned == "CYOW_TWR" }, func(v exploration.View) bool {
			return v.Place == "hold14" && v.Flags["read back"]
		}},
		{"crossing", func(v exploration.View) bool {
			tower, ground := string(v.States["CYOW_TWR"]), string(v.States["CYOW_GND"])
			if strings.Contains(ground, `"givenBack":true`) {
				back.Store(true)
			}
			if strings.Contains(tower, `"held":true}`) && strings.Contains(ground, `"wayId"`) {
				again.Store(true)
			}
			return v.Tuned == "CYOW_GND" && v.Flags["crossed once"]
		}, func(v exploration.View) bool { return v.Place == "crossed" }},
	})
	assert.True(t, back.Load(), "the way beyond was given back in some state")
	assert.True(t, again.Load(), "and asked for and taken again")
}
