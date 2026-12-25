package aipilot

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// silent is a channel record that says every channel is busy for a while yet.
type silent struct{}

func (*silent) Occupy(context.Context, contract.FrequencyHz, frequency.Site, string, time.Time) error {
	return nil
}
func (*silent) Release(context.Context, contract.FrequencyHz, string) error { return nil }
func (*silent) QuietFrom(_ context.Context, _ contract.FrequencyHz, _ frequency.Site, now time.Time, _ ...string) (time.Time, error) {
	return now.Add(10 * time.Second), nil
}

// At a simulated O'Hare forty pilots waited to speak, and each look at the
// channel read all 190 flights once for every one of them.
func TestPilotsWaitingTogetherReadWhoIsListeningOnce(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)
	read := 0
	p := &Pilots{minds: map[string]*pilotMind{}, cockpit: &Cockpit{flights: map[string]*boarded{}}, log: slog.Default(),
		cfg: PilotsConfig{Occupancy: &silent{}, Audible: func(context.Context, time.Time) func(string, contract.FrequencyHz) bool {
			read++
			return func(string, contract.FrequencyHz) bool { return true }
		}}}
	var ready []work
	for i := range 40 {
		id := "AAL" + strconv.Itoa(i)
		action := Action{Kind: Press, Item: panel.PilotMenuItem{Key: "pushback"}}
		p.cockpit.flights[id] = &boarded{}
		p.minds[id] = &pilotMind{action: action, due: now}
		ready = append(ready, work{flightID: id, action: action})
	}

	assert.Empty(t, p.onAQuietChannel(t.Context(), now, ready), "the channel is busy")
	assert.Equal(t, 1, read)
	assert.Empty(t, p.onAQuietChannel(t.Context(), now, nil))
	assert.Equal(t, 1, read, "nobody with a call due, nothing to read")
}
