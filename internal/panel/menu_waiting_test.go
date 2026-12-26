package panel_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// slowFor takes until it is let go over one flight's menus.
type slowFor struct {
	flightID string
	letGo    chan struct{}
}

func (s *slowFor) Send(ctx context.Context, menu atcruntime.MenuEvent) (bool, error) {
	if menu.FlightID == s.flightID {
		select {
		case <-s.letGo:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return true, nil
}

// One aircraft's menus wait for nobody else's, and stay in the order they were
// decided.
func TestOneAircraftsMenusHoldUpNoOther(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	fence := &slowFor{flightID: "flight-2", letGo: make(chan struct{})}
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{Consumer: "test", Fence: fence,
		Pace: event.Pace{ReadBlock: 20 * time.Millisecond}}, quiet())
	require.NoError(t, err)
	for _, each := range [][2]string{{"flight-2", "other"}, {"flight-1", "first"}, {"flight-1", "second"}} {
		menu := aMenu()
		menu.FlightID, menu.Menu.Items = each[0], []contract.MenuItem{{Key: each[1], Label: each[1]}}
		envelope, err := event.New(each[1], event.TypeControllerMenu, time.Now(), menu)
		require.NoError(t, err)
		envelope.FlightID = menu.FlightID
		_, err = f.streams.Publish(t.Context(), menuStream, envelope)
		require.NoError(t, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- carrier.Run(ctx) }()
	assert.Eventually(t, func() bool { return len(f.menusSent(t)) == 2 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, []string{"first", "second"}, f.menusSent(t))
	close(fence.letGo)
	stop()
	require.NoError(t, <-done)
}
