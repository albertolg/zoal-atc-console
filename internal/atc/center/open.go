package center

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Center's open tier (docs/architecture/lookups.md, tier 2).
//
// When the catalogue placed a question on nothing and the explanation says it
// is information this position could find out, the model is handed these
// tools and looks around. They read the same ports the catalogue does, with
// arguments open rather than enumerated — any airport, any fix, any reading —
// and every one of them only reads. The sentence the model writes from what
// they returned is said only if answer.Grounded passes it, and is said in
// Center's voice: its numbers read the way a controller reads them.
//
// None of it runs unless an operator switched the tier on for Center
// (contract.SettingOpenLookups). Off, the explanation is not offered
// look_it_up, and Center is the console it was before this existed.

// openEnabled is whether an operator has switched the open tier on for Center.
func (m *Module) openEnabled(ctx context.Context) bool {
	if m.settings == nil || m.model == nil {
		return false
	}
	on, err := m.settings.Enabled(ctx, contract.SettingOpenLookups, contract.RoleCenter)
	return err == nil && on
}

// weatherText is an observation decoded, the way the model reads it and the
// way its sentence is checked: every value a plain number with its unit.
func weatherText(icao string, observation contract.Observation) string {
	parts := []string{icao}
	if !observation.ObservedAt.IsZero() {
		parts[0] += " observed " + observation.ObservedAt.UTC().Format("1504") + "Z"
	}
	wind := observation.Wind
	switch {
	case wind.Calm:
		parts = append(parts, "wind calm")
	case wind.Variable && wind.SpeedKts > 0:
		parts = append(parts, fmt.Sprintf("wind variable at %d knots", wind.SpeedKts))
	case wind.SpeedKts > 0:
		text := fmt.Sprintf("wind %03d at %d knots", wind.DirectionDeg, wind.SpeedKts)
		if wind.GustKts > wind.SpeedKts {
			text += fmt.Sprintf(" gusting %d", wind.GustKts)
		}
		parts = append(parts, text)
	}
	if observation.CAVOK {
		parts = append(parts, "CAVOK")
	} else if observation.VisibilityMeters > 0 {
		parts = append(parts, fmt.Sprintf("visibility %d SM", int(math.Round(float64(observation.VisibilityMeters)/1609.344))))
	}
	cover := map[string]string{"FEW": "few", "SCT": "scattered", "BKN": "broken", "OVC": "overcast"}
	for _, layer := range observation.Clouds {
		if said, known := cover[layer.Cover]; known && layer.BaseFtAGL > 0 {
			parts = append(parts, fmt.Sprintf("%s %d ft", said, layer.BaseFtAGL))
		}
	}
	if observation.TemperatureC != nil {
		parts = append(parts, fmt.Sprintf("temperature %d", *observation.TemperatureC))
	}
	if observation.DewpointC != nil {
		parts = append(parts, fmt.Sprintf("dewpoint %d", *observation.DewpointC))
	}
	switch {
	case observation.AltimeterUnit == contract.PressureHPa && observation.AltimeterHPa > 0:
		parts = append(parts, fmt.Sprintf("QNH %d", int(math.Round(observation.AltimeterHPa))))
	case observation.AltimeterInHg > 0:
		parts = append(parts, fmt.Sprintf("altimeter %.2f", observation.AltimeterInHg))
	}
	return strings.Join(parts, ", ")
}

func mhz(frequency contract.FrequencyHz) string {
	return strconv.FormatFloat(float64(frequency)/1e6, 'f', 3, 64)
}

// lookedItUp is the open tier for a question the explanation said could be
// looked up, as Center's reply.
func (m *Module) lookedItUp(ctx context.Context, state State, input contract.Input, asked answer.Question,
	situation answer.Situation, wanted string, stateVersion uint64) (answer.Reply, *outgoing) {
	found := questions.Open(ctx, m.model, m.tools(ctx, state, input), situation, input, asked, wanted, stateVersion)
	if found.Waiting != nil {
		return answer.Reply{}, &outgoing{open: found.Waiting}
	}
	return m.openReply(input, asked, wanted, found), nil
}

// openReply is the open tier's answer as Center's reply: its checked sentence
// in Center's voice, or the "unable" the pilot would have heard anyway.
func (m *Module) openReply(input contract.Input, asked answer.Question, wanted string, found answer.OpenAnswer) answer.Reply {
	callsign := input.Flight.Callsign
	if !found.Said() {
		return replied(input, notMyFactWords(callsign), func(text string) answer.Reply {
			return questions.LookedUpReply(asked, wanted, found, text)
		})
	}
	return replied(input, address(callsign, literal(spokenSentence(found.Sentence))), func(text string) answer.Reply {
		return questions.LookedUpReply(asked, wanted, found, text)
	})
}

var (
	spokenNumber = regexp.MustCompile(`\d+(?:\.\d+)?`)
	units        = strings.NewReplacer(" NM", " miles", " nm", " miles", " kt", " knots", " KT", " knots", " ft", " feet")
	zulu         = regexp.MustCompile(`\b(\d{4})Z\b`)
	// runwayPair is a runway named by both ends, 15R/33L; runwaySide one end
	// with its letter, 22L. A runway without a letter is a number like any
	// other, said digit by digit.
	runwayPair = regexp.MustCompile(`\b(\d{1,2}[LRC]?)/(\d{1,2}[LRC]?)\b`)
	runwaySide = regexp.MustCompile(`\b\d{1,2}[LRC]\b`)
)

// spokenSentence is the model's checked sentence with its numbers said the way
// a controller says them: digit by digit, "decimal" in a frequency, a pressure
// read as four digits, thousands said as thousands, a time as zulu.
func spokenSentence(sentence string) string {
	// A time first, digit by digit, so the thousands rule below never reads
	// 1100Z as "one thousand one hundred".
	sentence = zulu.ReplaceAllStringFunc(sentence, func(time string) string {
		return contract.SpokenDigits(strings.TrimSuffix(time, "Z")) + " zulu"
	})
	// Runways next, as they are said: "one five right, three three left".
	sentence = runwayPair.ReplaceAllStringFunc(sentence, func(pair string) string {
		ends := strings.SplitN(pair, "/", 2)
		return spokenRunway(ends[0]).In(contract.LanguageEnglish) + ", " + spokenRunway(ends[1]).In(contract.LanguageEnglish)
	})
	sentence = runwaySide.ReplaceAllStringFunc(sentence, func(runway string) string {
		return spokenRunway(runway).In(contract.LanguageEnglish)
	})
	sentence = units.Replace(sentence)
	return spokenNumber.ReplaceAllStringFunc(sentence, func(number string) string {
		whole, fraction, decimal := strings.Cut(number, ".")
		switch {
		case decimal && len(whole) >= 3:
			// A frequency: 118.700 is "one one eight decimal seven".
			fraction = strings.TrimRight(fraction, "0")
			if fraction == "" {
				fraction = "0"
			}
			return contract.SpokenDigits(whole) + " decimal " + contract.SpokenDigits(fraction)
		case decimal:
			// A pressure in inches: 29.92 is "two niner niner two".
			return contract.SpokenDigits(whole + fraction)
		}
		if value, err := strconv.Atoi(whole); err == nil && value >= 1000 && value%100 == 0 {
			return heightWords(value).In(contract.LanguageEnglish)
		}
		return contract.SpokenDigits(whole)
	})
}
