package contract

import (
	"context"
	"math"
	"time"
)

// Wind as reported in an observation.
//
// Variable and Calm are separate from a direction of zero because they are
// different facts. Calm is no wind at all and every runway is into it;
// variable is wind with no usable direction, which is not the same as wind
// from the north.
type Wind struct {
	DirectionDeg int  `json:"direction_deg"`
	Variable     bool `json:"variable,omitempty"`
	Calm         bool `json:"calm,omitempty"`
	SpeedKts     int  `json:"speed_kts"`
	GustKts      int  `json:"gust_kts,omitempty"`
	// VariableFromDeg and VariableToDeg bound a direction that is swinging but
	// still reportable, the "180V240" a report carries alongside a direction.
	VariableFromDeg int `json:"variable_from_deg,omitempty"`
	VariableToDeg   int `json:"variable_to_deg,omitempty"`
}

// Known reports whether the wind has a direction anything can be chosen from.
func (w *Wind) Known() bool { return !w.Variable && !w.Calm && w.SpeedKts > 0 }

// HeadwindOn is the component of this wind along a runway heading, negative
// when it is a tailwind. Choosing a runway is choosing the largest of these.
func (w *Wind) HeadwindOn(runwayHeadingDeg float64) float64 {
	if w.Calm || w.Variable {
		return 0
	}
	off := (float64(w.DirectionDeg) - runwayHeadingDeg) * math.Pi / 180
	return float64(w.SpeedKts) * math.Cos(off)
}

// CrosswindOn is the component across a runway heading, always positive.
func (w *Wind) CrosswindOn(runwayHeadingDeg float64) float64 {
	if w.Calm || w.Variable {
		return 0
	}
	off := (float64(w.DirectionDeg) - runwayHeadingDeg) * math.Pi / 180
	return math.Abs(float64(w.SpeedKts) * math.Sin(off))
}

// CloudLayer is one reported layer.
type CloudLayer struct {
	// Cover is FEW, SCT, BKN or OVC.
	Cover string `json:"cover"`
	// BaseFtAGL is height above the field, not above sea level.
	BaseFtAGL int `json:"base_ft_agl"`
	// Convective marks a cumulonimbus or towering cumulus layer.
	Convective bool `json:"convective,omitempty"`
}

// Ceiling reports whether a layer is a ceiling: broken or overcast.
func (c *CloudLayer) Ceiling() bool { return c.Cover == "BKN" || c.Cover == "OVC" }

// PressureUnit is the convention a station reported its altimeter setting in.
type PressureUnit string

const (
	PressureInHg PressureUnit = "inhg"
	PressureHPa  PressureUnit = "hpa"
)

// Observation is one station's reported weather.
//
// It is what was observed, not what is true now. ObservedAt is carried so a
// controller can tell a fresh report from an hour-old one, because reading an
// hour-old altimeter setting onto a radio is worse than reading none.
type Observation struct {
	Station    string    `json:"station"`
	ObservedAt time.Time `json:"observed_at"`
	Wind       Wind      `json:"wind"`
	// VisibilityMeters is 10000 for the "9999" that means ten kilometres or
	// more. Zero means the report did not say.
	VisibilityMeters int          `json:"visibility_meters,omitempty"`
	CAVOK            bool         `json:"cavok,omitempty"`
	Clouds           []CloudLayer `json:"clouds,omitempty"`
	// VerticalVisibilityFt is set instead of clouds when the sky is obscured.
	VerticalVisibilityFt int  `json:"vertical_visibility_ft,omitempty"`
	TemperatureC         *int `json:"temperature_c,omitempty"`
	DewpointC            *int `json:"dewpoint_c,omitempty"`
	// AltimeterHPa and AltimeterInHg are both filled from whichever the report
	// carried, because a controller reads one and a pilot may set the other.
	AltimeterHPa  float64 `json:"altimeter_hpa,omitempty"`
	AltimeterInHg float64 `json:"altimeter_inhg,omitempty"`
	// AltimeterUnit is the convention the station itself published in. Both
	// values above are converted, but only one of them was reported, and which
	// one is what a controller says on the radio: a field reporting Q1013 gives
	// a QNH and a field reporting A2992 gives an altimeter setting. Reading the
	// converted number instead is a pilot setting a pressure nobody published.
	AltimeterUnit PressureUnit `json:"altimeter_unit,omitempty"`
	// Phenomena are the present-weather groups as written: "-RA", "BR", "TSRA".
	Phenomena []string `json:"phenomena,omitempty"`
	Auto      bool     `json:"auto,omitempty"`
	Raw       string   `json:"raw,omitempty"`
}

// CeilingFtAGL is the lowest broken or overcast layer, or zero when the sky is
// reported clear of one.
func (o *Observation) CeilingFtAGL() int {
	lowest := 0
	for _, layer := range o.Clouds {
		if !layer.Ceiling() {
			continue
		}
		if lowest == 0 || layer.BaseFtAGL < lowest {
			lowest = layer.BaseFtAGL
		}
	}
	if lowest == 0 && o.VerticalVisibilityFt > 0 {
		return o.VerticalVisibilityFt
	}
	return lowest
}

// Weather is the read-only weather port available to a controller.
//
// An airport nothing has reported for is absent rather than calm and clear: a
// controller with no observation must say so, not read out a fair-weather
// report it made up.
type Weather interface {
	Observed(ctx context.Context, airportID string) (Observation, bool, error)
}

// WeatherFunc adapts a function, for tests and small compositions.
type WeatherFunc func(context.Context, string) (Observation, bool, error)

func (f WeatherFunc) Observed(ctx context.Context, airportID string) (Observation, bool, error) {
	return f(ctx, airportID)
}

// FreshObservation is the report of the field a position works, where there is
// one no older than goodFor. An old report is worse than none, and how old that
// is, is the role's.
func FreshObservation(ctx context.Context, weather Weather, input Input, goodFor time.Duration) (Observation, bool) {
	if weather == nil || input.Station.Facility == "" {
		return Observation{}, false
	}
	observation, found, err := weather.Observed(ctx, input.Station.Facility)
	if err != nil || !found || observation.ObservedAt.IsZero() ||
		input.OccurredAt.Sub(observation.ObservedAt) > goodFor {
		return Observation{}, false
	}
	return observation, true
}
