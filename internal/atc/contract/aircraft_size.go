package contract

import "context"

// AircraftSize is what a type designator's published dimensions say about
// where it fits: a stand is sized by the wingspan it can take.
type AircraftSize struct {
	WingspanFt float64 `json:"wingspan_ft"`
	// Engine is the published engine class: "jet", "turboprop", "piston"
	// and so on, which is what a stand's aircraft classes are written in.
	Engine string `json:"engine,omitempty"`
	// LengthFt is from nose to tail, 0 where it is not published.
	LengthFt float64 `json:"length_ft,omitempty"`
}

// CodeLetter is the ICAO aerodrome reference code letter for the wingspan
// (Annex 14 Vol I, Table 1-1): A below 15 m, B below 24, C below 36, D below
// 52, E below 65, F below 80. Nothing where the wingspan is not known.
func (s *AircraftSize) CodeLetter() string {
	return CodeLetterForWingspan(s.WingspanFt)
}

// CodeLetterForWingspan is the ICAO code letter for a wingspan in feet.
func CodeLetterForWingspan(wingspanFt float64) string {
	meters := wingspanFt * 0.3048
	switch {
	case wingspanFt <= 0:
		return ""
	case meters < 15:
		return "A"
	case meters < 24:
		return "B"
	case meters < 36:
		return "C"
	case meters < 52:
		return "D"
	case meters < 65:
		return "E"
	case meters < 80:
		return "F"
	}
	return ""
}

// AircraftSizes answers a type designator's published dimensions.
type AircraftSizes interface {
	AircraftSize(ctx context.Context, designator string) (AircraftSize, bool)
}

// AircraftSizesFunc adapts a function, for tests and small compositions.
type AircraftSizesFunc func(ctx context.Context, designator string) (AircraftSize, bool)

func (f AircraftSizesFunc) AircraftSize(ctx context.Context, designator string) (AircraftSize, bool) {
	return f(ctx, designator)
}
