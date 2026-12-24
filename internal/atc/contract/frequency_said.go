package contract

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// FrequenciesSaid is every VHF air-band channel a transmission names, in the
// forms a transcript carries them: "118.35", "119,1", "one one eight point
// three five", "one two one decimal niner".
//
// It is text mechanics with no role in it, the same kind of helper as
// SpokenHeadingDegrees: what a role does about a frequency it heard stays the
// role's.
func FrequenciesSaid(text string) []FrequencyHz {
	var out []FrequencyHz
	seen := map[FrequencyHz]bool{}
	add := func(mhz float64) {
		if mhz < 118 || mhz > 137 {
			return
		}
		hz := FrequencyHz(math.Round(mhz*1000) * 1000)
		if !seen[hz] {
			seen[hz] = true
			out = append(out, hz)
		}
	}
	for _, match := range numericFrequency.FindAllString(text, -1) {
		if mhz, err := strconv.ParseFloat(strings.ReplaceAll(match, ",", "."), 64); err == nil {
			add(mhz)
		}
	}
	// Spoken digits: a run of digit words with one "point" or "decimal".
	var digits strings.Builder
	flush := func() {
		if s := digits.String(); strings.Count(s, ".") == 1 && !strings.HasSuffix(s, ".") {
			if mhz, err := strconv.ParseFloat(s, 64); err == nil {
				add(mhz)
			}
		}
		digits.Reset()
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return r == ' ' || r == ',' || r == '-'
	}) {
		word = strings.Trim(word, ".!?")
		if d, ok := digitWords[word]; ok {
			digits.WriteString(d)
			continue
		}
		if (word == "point" || word == "decimal") && digits.Len() > 0 {
			digits.WriteString(".")
			continue
		}
		flush()
	}
	flush()
	return out
}

// NamesAnotherFrequency reports that a transmission names an air-band channel
// that is not this one.
func NamesAnotherFrequency(text string, own FrequencyHz) bool {
	for _, said := range FrequenciesSaid(text) {
		if said != own {
			return true
		}
	}
	return false
}

var numericFrequency = regexp.MustCompile(`\b1[1-3][0-9][.,][0-9]{1,3}\b`)

var digitWords = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "tree": "3", "four": "4",
	"fower": "4", "five": "5", "fife": "5", "six": "6", "seven": "7",
	"eight": "8", "nine": "9", "niner": "9",
}
