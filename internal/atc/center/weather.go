package center

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The destination's weather, read to a pilot who asks for it.
//
// A centre controller asked "what's the weather doing in Ottawa" reads the
// latest observation off their display: the time, the wind, the visibility,
// the cloud that matters and the altimeter. Toronto Center was asked exactly
// that at FL387 and said it had no information, because nothing on its sheet
// was weather. The observation is the field's own, as the simulator reports
// it; nothing here forecasts or invents one. Where there is no current
// observation the pilot is sent to the field's ATIS instead, and only where
// the field publishes one.

// observationGood is how old an observation may be and still be read out. A
// field reports hourly, so two hours is one missed report; beyond that it is
// somebody else's weather.
const observationGood = 2 * time.Hour

// destination is the field this aircraft is going to: the strip's, else the
// plan it filed.
func (m *Module) destination(ctx context.Context, input contract.Input) string {
	if m.strips != nil {
		if strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && onTheBoard {
			if field := strings.TrimSpace(strip.DestinationICAO); field != "" {
				return strings.ToUpper(field)
			}
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			return strings.ToUpper(strings.TrimSpace(plan.Destination))
		}
	}
	return ""
}

// destinationWeather is the destination's current observation, when there is
// one young enough to read.
func (m *Module) destinationWeather(ctx context.Context, input contract.Input) (string, contract.Observation, bool) {
	field := m.destination(ctx, input)
	if field == "" || m.weather == nil {
		return "", contract.Observation{}, false
	}
	observation, found, err := m.weather.Observed(ctx, field)
	if err != nil || !found {
		return "", contract.Observation{}, false
	}
	if !observation.ObservedAt.IsZero() && !input.OccurredAt.IsZero() &&
		input.OccurredAt.Sub(observation.ObservedAt) > observationGood {
		return "", contract.Observation{}, false
	}
	return field, observation, true
}

// destinationATIS is the destination's published ATIS channel.
func (m *Module) destinationATIS(ctx context.Context, input contract.Input) (string, contract.Broadcast, bool) {
	field := m.destination(ctx, input)
	if field == "" || m.atis == nil {
		return "", contract.Broadcast{}, false
	}
	broadcast, published, err := m.atis.Current(ctx, field)
	if err != nil || !published || broadcast.FrequencyHz == 0 {
		return "", contract.Broadcast{}, false
	}
	return field, broadcast, true
}

// fieldWords is a field as it is named on the radio: its city, then its
// published name, then its identifier spelled.
func (m *Module) fieldWords(ctx context.Context, icao string) string {
	if m.airports != nil {
		if airport, found, err := m.airports.Airport(ctx, icao); err == nil && found {
			if city := strings.TrimSpace(airport.City); city != "" {
				return city
			}
			if name := strings.TrimSpace(airport.Name); name != "" {
				return name
			}
		}
	}
	return contract.SpellOut(icao)
}

// weatherDetail is the observation as the model sees it on the sheet: what
// field it is, and the report. The model chooses the key; this text is never
// spoken.
func weatherDetail(field string, observation contract.Observation) string {
	detail := "at " + field
	if !observation.ObservedAt.IsZero() {
		detail += ", observed " + observation.ObservedAt.UTC().Format("1504") + "Z"
	}
	if raw := strings.TrimSpace(observation.Raw); raw != "" {
		return detail + ": " + raw
	}
	return detail
}

// weatherWords is the observation said: "Ottawa weather at one seven zero zero
// zulu, wind two five zero at one zero, visibility one five miles, broken four
// thousand, temperature five, altimeter two niner niner two".
func weatherWords(field string, observation contract.Observation, standard contract.Standard) contract.Words {
	parts := []contract.Words{line("weather_at", "place", field)}
	if !observation.ObservedAt.IsZero() {
		parts[0] = line("weather_at_time", "place", field, "time", digits(observation.ObservedAt.UTC().Format("1504")))
	}
	if wind := windWords(observation.Wind, standard); wind != nil {
		parts = append(parts, wind)
	}
	if observation.CAVOK {
		parts = append(parts, line("cavok"))
	} else {
		if observation.VisibilityMeters > 0 {
			parts = append(parts, line("visibility", "distance", visibilityWords(observation.VisibilityMeters, standard)))
		}
		parts = append(parts, skyWords(observation)...)
	}
	if t := observation.TemperatureC; t != nil {
		parts = append(parts, line("temperature", "value", signedWords(*t)))
	}
	if pressure := pressureWords(observation); pressure != nil {
		parts = append(parts, pressure)
	}
	if len(parts) == 1 {
		return nil
	}
	return joined(", ", parts...)
}

func windWords(wind contract.Wind, standard contract.Standard) contract.Words {
	lines := contract.WindLines{Calm: "wind_calm", Variable: "wind_variable_at", Steady: "wind_at", Gusting: "gusting"}
	if standard.ICAOFamily() {
		lines.Steady, lines.Unit = "wind_degrees", "knots"
	}
	return messages.Wind(wind, lines)
}

// visibilityWords is statute miles in North America and metres or kilometres
// under ICAO, as the field's own report states it.
func visibilityWords(meters int, standard contract.Standard) contract.Words {
	if standard.ICAOFamily() {
		if meters >= 10000 {
			return line("ten_km_or_more")
		}
		if meters < 5000 {
			return line("metres", "distance", digits(strconv.Itoa(max((meters+50)/100*100, 100))))
		}
		return line("kilometres", "distance", digits(strconv.Itoa(meters/1000)))
	}
	miles := float64(meters) / 1609.344
	if miles < 1 {
		return line("less_than_a_mile")
	}
	return line("statute_miles", "distance", spokenDistance(miles))
}

// skyWords is each reported layer, lowest first, up to the first ceiling.
func skyWords(observation contract.Observation) []contract.Words {
	if observation.VerticalVisibilityFt > 0 {
		return []contract.Words{line("vertical_visibility", "level", heightWords(observation.VerticalVisibilityFt))}
	}
	cover := map[string]string{"FEW": "cloud_few", "SCT": "cloud_scattered", "BKN": "cloud_broken", "OVC": "cloud_overcast"}
	var words []contract.Words
	for _, layer := range observation.Clouds {
		key, known := cover[layer.Cover]
		if !known || layer.BaseFtAGL <= 0 {
			continue
		}
		words = append(words, line(key, "level", heightWords(layer.BaseFtAGL)))
		if layer.Ceiling() {
			break
		}
	}
	return words
}

// heightWords is a cloud base said in thousands and hundreds.
func heightWords(feet int) contract.Words {
	if feet/100 == 0 {
		return line("hundreds_1")
	}
	return spokenThousands(feet)
}

func signedWords(value int) contract.Words {
	if value < 0 {
		return line("minus", "value", digits(strconv.Itoa(-value)))
	}
	return digits(strconv.Itoa(value))
}

// pressureWords is the altimeter in the convention the field reported it in:
// an altimeter setting where it reported inches, a QNH where it reported
// hectopascals.
func pressureWords(observation contract.Observation) contract.Words {
	switch observation.AltimeterUnit {
	case contract.PressureHPa:
		if observation.AltimeterHPa > 0 {
			return line("qnh", "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
		}
	default:
		if observation.AltimeterInHg > 0 {
			return line("altimeter", "digits", digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100)))))
		}
	}
	return nil
}
