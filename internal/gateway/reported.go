package gateway

import (
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// ReportedFlight is the flight a position report is about. It is read from the
// report, because a console before #1567 names none on a real pilot's envelope.
func ReportedFlight(envelope *event.Envelope) string {
	var report Identity
	if envelope.Type != event.TypePluginTelemetry || json.Unmarshal(envelope.Payload, &report) != nil {
		return ""
	}
	return report.FlightID
}
