package runwayinuse

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

type memoryDecisions struct {
	mu       sync.Mutex
	decision Decision
	revision int64
	// overtake, when set, is written by "another console" just before this
	// one's next Decide, once.
	overtake *Decision
}

func (m *memoryDecisions) Decided(context.Context, string) (Decision, int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.decision, m.revision, m.revision > 0, nil
}

func (m *memoryDecisions) Decide(_ context.Context, _ string, revision int64, next Decision) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.overtake != nil {
		m.decision, m.overtake = *m.overtake, nil
		m.revision++
	}
	if revision != m.revision {
		return false, nil
	}
	m.decision = next
	m.revision++
	return true, nil
}

var ottawa = []contract.Runway{{Ends: []contract.RunwayEnd{{Ident: "07"}, {Ident: "25"}}}}

func asked(t *testing.T, c *Fields, minute, from, speed int) string {
	t.Helper()
	observation := contract.Observation{
		Station: "CYOW", ObservedAt: time.Date(2026, 11, 29, 14, minute, 0, 0, time.UTC),
		Wind: contract.Wind{DirectionDeg: from, SpeedKts: speed},
	}
	fresh, chosen := Select(observation, true, nil, ottawa, nil)
	choice, ok, err := c.decide(context.Background(), "cyow", func(string) (Choice, bool) { return fresh, chosen }, observation, true, &navdata.Airport{Surface: contract.Surface{Runways: ottawa}})
	require.NoError(t, err)
	require.True(t, ok)
	return choice.Ident
}

// The wind on the boundary backs and veers between reports; the field turns
// once, on the second report in a row for the other end, and says so once
// however many times it is asked.
func TestTheFieldTurnsOnceAndSaysSoOnce(t *testing.T) {
	decisions := &memoryDecisions{}
	var changes []Change
	c := &Fields{decisions: decisions, config: Config{Changed: func(_ context.Context, change Change) {
		changes = append(changes, change)
	}}}

	assert.Equal(t, "25", asked(t, c, 0, 200, 8))
	assert.Equal(t, "25", asked(t, c, 0, 200, 8), "the same report asked again")
	assert.Equal(t, "25", asked(t, c, 30, 160, 8), "one report leaning toward 07")
	assert.Equal(t, "25", asked(t, c, 30, 160, 8))
	assert.Empty(t, changes)

	assert.Equal(t, "07", asked(t, c, 59, 160, 8), "the second in a row")
	assert.Equal(t, "07", asked(t, c, 59, 160, 8))
	require.Len(t, changes, 1)
	assert.Equal(t, Change{Airport: "CYOW", From: "25", To: "07", Reason: "most into wind",
		At: time.Date(2026, 11, 29, 14, 59, 0, 0, time.UTC)}, changes[0])
	assert.Equal(t, "runway-change:CYOW:1795964340", changes[0].ID(), "one field, one observation")
}

// A console that loses the race to record a decision reads the one recorded,
// and does not announce a change it did not record.
func TestTheConsoleThatLosesTheRaceReadsTheWinner(t *testing.T) {
	decisions := &memoryDecisions{}
	calls := 0
	c := &Fields{decisions: decisions, config: Config{Changed: func(context.Context, Change) { calls++ }}}
	assert.Equal(t, "25", asked(t, c, 0, 250, 10))

	winner := decisions.decision
	winner.BasedOn = time.Date(2026, 11, 29, 14, 30, 0, 0, time.UTC)
	winner.Choice = Choice{Ident: "07", Reason: "most into wind"}
	decisions.overtake = &winner

	// This console would have turned at once for the tailwind; the other
	// already did, from the same report.
	assert.Equal(t, "07", asked(t, c, 30, 70, 12))
	assert.Zero(t, calls, "the change was announced by the console that lost the race")
}
