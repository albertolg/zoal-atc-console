package flightreplay

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// fieldWeather is the weather written into a recording by hand, for one that
// has none of its own.
//
// An aircraft the console flies sends no weather, and the live console had the
// field's from elsewhere, so a recording of one replayed with no runway in use,
// no altimeter and no reason to vector anybody to an instrument approach:
// Perth gave NWK2741 four headings on the day and none in the replay. weather.txt
// holds the reports that were current then, in the simulator's own format, the
// issue time on one line and the report on the next. Each arrives when it was
// issued, or at the start for one already out.
func fieldWeather(dir string, start time.Time) ([]event.Envelope, error) {
	path := filepath.Join(dir, "weather.txt")
	text, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("flightreplay: %w", err)
	}
	var out []event.Envelope
	for block := range strings.SplitSeq(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		header, _, _ := strings.Cut(block, "\n")
		at, err := time.Parse("2006/01/02 15:04", strings.TrimSpace(header))
		if err != nil {
			return nil, fmt.Errorf("flightreplay: %s: a report needs the time it was issued: %w", path, err)
		}
		if at.Before(start) {
			at = start
		}
		envelope, err := event.New(fmt.Sprintf("weather.txt-%d", len(out)), event.TypeWeatherReported, at,
			gateway.WeatherReport{ReportedAt: at, Text: block})
		if err != nil {
			return nil, err
		}
		out = append(out, envelope)
	}
	return out, nil
}

// seedWeather is the field's weather as the console already knew it when the
// replay begins.
//
// The client sends the simulator's real-weather file every ten minutes, so the
// first one in a capture arrives about ten minutes into the flight. A live
// console has had weather in Redis since long before; a replay starts with
// none. In the convoy out of Ottawa, which connected at 14:05 and first
// reported weather at 14:14, Ground had no runway in use and asked AC21 and
// AC22 "say destination" when they called ready to taxi, and Tower cleared
// AC21 for takeoff with no wind.
//
// So the first report is published again at the start, and only the
// observations in it that had been issued by then: a seed may know what was
// published before the replay begins and nothing after. Each block of the file
// is the issue time on one line and the report on the next.
func seedWeather(first item, start time.Time) (item, bool) {
	if !first.at.After(start) {
		return item{}, false
	}
	var payload map[string]any
	if err := json.Unmarshal(first.envelope.Payload, &payload); err != nil {
		return item{}, false
	}
	text, _ := payload["text"].(string)
	var kept []string
	for block := range strings.SplitSeq(text, "\n\n") {
		header, _, found := strings.Cut(strings.TrimSpace(block), "\n")
		if !found {
			continue
		}
		issued, err := time.Parse("2006/01/02 15:04", strings.TrimSpace(header))
		if err != nil || issued.After(start) {
			continue
		}
		kept = append(kept, strings.TrimSpace(block))
	}
	if len(kept) == 0 {
		return item{}, false
	}
	payload["text"] = strings.Join(kept, "\n\n")
	payload["reported_at"] = start.Format(time.RFC3339Nano)
	body, err := json.Marshal(payload)
	if err != nil {
		return item{}, false
	}
	seeded := first
	seeded.at = start
	seeded.envelope.ID = first.envelope.ID + ":seed"
	seeded.envelope.OccurredAt = start
	seeded.envelope.Payload = body
	return seeded, true
}
