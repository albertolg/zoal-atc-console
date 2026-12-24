package transmission

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Traffic called to an aircraft the console flies waits for everything an
// aircraft has to act on; an answer to its own call does not, and a real
// pilot's traffic is a real pilot's.
func TestTrafficCalledToAnAIAircraftIsLast(t *testing.T) {
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	duty := func(flightID string, category contract.TransmissionCategory, stale time.Time) Duty {
		return waitingFor(event.Envelope{}, atcruntime.OutcomeEvent{FlightID: flightID, Outcome: contract.Outcome{
			Transmission: &contract.Transmission{Category: category, StaleAt: stale},
		}}, at, Timing{}).Duty
	}
	const ai = "ai:tt:5027:20261128"
	assert.Equal(t, DutySimulatedAdvisory, duty(ai, contract.CategoryAdvisory, at))
	assert.Equal(t, DutySimulated, duty(ai, contract.CategoryAdvisory, time.Time{}))
	assert.Equal(t, DutySimulated, duty(ai, contract.CategoryInstruction, at))
	assert.Equal(t, DutyRoutine, duty("pilot", contract.CategoryAdvisory, at))
	assert.Equal(t, DutyImmediate, duty(ai, contract.CategorySafetyAlert, at))
}
