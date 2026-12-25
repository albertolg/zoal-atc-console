package turn

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// RadioCapture is the radio as it was when PTT started. ObservedAgeMS makes
// uncertainty explicit when the client did not say which radio it keyed,
// because later telemetry may show another frequency than the one transmitted
// on.
type RadioCapture struct {
	TransmitCOM   int                  `json:"transmit_com,omitempty"`
	FrequencyHz   contract.FrequencyHz `json:"frequency_hz,omitempty"`
	ObservedAt    time.Time            `json:"observed_at"`
	ObservedAgeMS uint64               `json:"observed_age_ms,omitempty"`
	Certain       bool                 `json:"certain"`
}

// Order assigns a stable contiguous ordinal to each completed turn in one
// flight. Reassigning the same turn ID returns the original ordinal.
type Order interface {
	Assign(context.Context, string, string) (uint64, error)
}
