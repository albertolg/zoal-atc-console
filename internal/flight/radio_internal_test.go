package flight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// The channel a pilot is on is the active radio's, as the simulator says which
// is active. Read off the other one, every reply goes to a channel the pilot
// is not listening to. A simulator that does not say is on its first.
func TestThePilotIsOnTheRadioTheSimulatorSaysIsActive(t *testing.T) {
	for name, tc := range map[string]struct {
		active int
		want   contract.FrequencyHz
	}{
		"the first":  {1, 121_900_000},
		"the second": {2, 118_825_000},
		"not said":   {0, 121_900_000},
	} {
		t.Run(name, func(t *testing.T) {
			observed, err := observationFrom(gateway.TelemetryReport{ObservedAt: time.Now(), State: &wire.TelemetrySnapshot{
				ActiveCOM: tc.active, COM1FreqMHz: 121.9, COM2FreqMHz: 118.825,
			}})
			require.NoError(t, err)
			assert.Equal(t, tc.want, observed.ActiveFrequencyHz)
		})
	}
}
