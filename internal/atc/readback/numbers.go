package readback

import (
	"strconv"
	"strings"
)

// Numerals is text with digits said one at a time written as the number, the
// form the transcriber writes a pilot's words in: "climb and maintain one two
// thousand" is "climb and maintain 12000". The readback check reads a
// controller's words this way; the scenario harness reads them this way to
// check that a transmission says the values its elements carry.
func Numerals(text string) string { return numerals(text) }

// numerals writes digits said one at a time as the number: "flight level three
// eight zero" is "flight level 380", "one two thousand" is "12000", "one two
// four point six five" is "124.65". Words that are not digits are left as they
// are, and so is any digit word standing alone in prose.
func numerals(text string) string {
	tokens := strings.Fields(text)
	var out []string
	for i := 0; i < len(tokens); {
		run, next, trailing := digitRun(tokens, i)
		if run == "" {
			out = append(out, tokens[i])
			i++
			continue
		}
		// "point" (North America) or "decimal" (ICAO, the UK) between two runs
		// is a decimal: a frequency.
		if trailing == "" && next+1 < len(tokens) && (bare(tokens[next]) == "POINT" || bare(tokens[next]) == "DECIMAL") {
			if fraction, after, tail := digitRun(tokens, next+1); fraction != "" {
				run, next, trailing = run+"."+fraction, after, tail
			}
		}
		if trailing == "" && next < len(tokens) && !strings.Contains(run, ".") {
			switch bare(tokens[next]) {
			case "THOUSAND":
				thousands, _ := strconv.Atoi(run)
				value := thousands * 1000
				trailing = punctuation(tokens[next])
				next++
				if trailing == "" {
					if hundreds, after, tail := digitRun(tokens, next); hundreds != "" && after < len(tokens) &&
						bare(tokens[after]) == "HUNDRED" && tail == "" {
						count, _ := strconv.Atoi(hundreds)
						value += count * 100
						trailing = punctuation(tokens[after])
						next = after + 1
					}
				}
				run = strconv.Itoa(value)
			case "HUNDRED":
				hundreds, _ := strconv.Atoi(run)
				run = strconv.Itoa(hundreds * 100)
				trailing = punctuation(tokens[next])
				next++
			}
		}
		out = append(out, run+trailing)
		i = next
	}
	return strings.Join(out, " ")
}

// digitRun reads the digit words from start, returning them as digits, the
// index after them, and the punctuation that ended the run.
func digitRun(tokens []string, start int) (string, int, string) {
	var digits strings.Builder
	index := start
	for index < len(tokens) {
		value, isDigit := numberWords[bare(tokens[index])]
		if !isDigit {
			break
		}
		digits.WriteByte(byte('0' + value))
		trailing := punctuation(tokens[index])
		index++
		if trailing != "" {
			return digits.String(), index, trailing
		}
	}
	return digits.String(), index, ""
}

// bare is a token as an upper-case word without its punctuation.
func bare(token string) string {
	return strings.ToUpper(strings.TrimRight(token, ",.;:!?"))
}

// punctuation is what a token ends with after its word.
func punctuation(token string) string {
	return token[len(strings.TrimRight(token, ",.;:!?")):]
}

// numbersIn is every run of digits in a text, as numbers.
func numbersIn(text string) []int {
	var found []int
	value, in := 0, false
	for _, char := range text + " " {
		if char >= '0' && char <= '9' {
			value, in = value*10+int(char-'0'), true
			if value > 99_000_000 {
				value = 99_000_000
			}
			continue
		}
		if in {
			found = append(found, value)
			value, in = 0, false
		}
	}
	return found
}

// sameNumber reports two quoted values that are the same number said two ways.
//
// A live clearance assigned twelve thousand feet, the pilot read back twelve
// thousand feet, and the model answered incorrect with expected "one two
// thousand (12000)" and heard "12000" — quoting the same altitude on both sides
// while insisting they differed. Its own prose explained why: it had read "one
// two thousand" as one thousand two hundred.
//
// Comparing the words caught nothing there, because the words really are
// different. Comparing what they mean catches it: a verdict that names one
// number as both the expected value and the heard one has named no difference,
// whatever it thought the words meant.
func sameNumber(expected, heard string) bool {
	first, hasFirst := spokenNumber(expected)
	second, hasSecond := spokenNumber(heard)
	if !hasFirst || !hasSecond {
		return false
	}
	if first == second {
		return true
	}
	// A flight level written bare is hundreds of feet, so "flight level three
	// four zero" and "340" are one level. This can only ever turn an
	// "incorrect" into "say again" and never into "correct", which is the safe
	// direction for a guess about what a model meant.
	return asFlightLevel(first) == second || first == asFlightLevel(second)
}

// asFlightLevel reads a bare number as a level, or zero when it is not one.
func asFlightLevel(value int) int {
	if value > 0 && value < 1000 {
		return value * 100
	}
	return 0
}

// spokenNumber is the number in a quoted value, whether it was written in
// digits or said in words.
//
// Only where the value resolves to exactly one number. "one two thousand
// (12000)" is twelve thousand said twice and resolves cleanly; a value with two
// different numbers in it is not one number and is left to the comparison of
// the words.
func spokenNumber(value string) (int, bool) {
	var found []int
	for _, segment := range segments(value) {
		if number, ok := numberIn(segment); ok {
			found = append(found, number)
		}
	}
	if len(found) == 0 {
		return 0, false
	}
	for _, number := range found[1:] {
		if number != found[0] {
			return 0, false
		}
	}
	return found[0], true
}

// segments splits a value into runs of words, breaking on the punctuation a
// model puts between one way of saying a number and another.
func segments(value string) [][]string {
	var all [][]string
	var current []string
	word := make([]rune, 0, 12)
	endWord := func() {
		if len(word) > 0 {
			current = append(current, string(word))
			word = word[:0]
		}
	}
	endSegment := func() {
		endWord()
		if len(current) > 0 {
			all = append(all, current)
			current = nil
		}
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z':
			word = append(word, char-32)
		case char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
			word = append(word, char)
		case char == ' ' || char == '\t':
			endWord()
		default:
			endSegment()
		}
	}
	endSegment()
	return all
}

// numberIn reads one run of words as a number, or reports that it is not one.
func numberIn(words []string) (int, bool) {
	spoken, sawSpoken := 0, false
	digits, sawDigits := 0, false
	level := false
	for _, word := range words {
		switch word {
		case "FLIGHT", "LEVEL":
			level = true
			continue
		case "AND", "MAINTAIN", "CLIMB", "DESCEND", "TO", "AT", "FT", "FEET":
			continue
		case "THOUSAND":
			if !sawSpoken {
				spoken, sawSpoken = 1, true
			}
			spoken *= 1000
			continue
		case "HUNDRED":
			if !sawSpoken {
				spoken, sawSpoken = 1, true
			}
			spoken *= 100
			continue
		}
		if value, single := numberWords[word]; single {
			spoken, sawSpoken = spoken*10+value, true
			continue
		}
		if value, whole := wholeNumberWords[word]; whole {
			spoken, sawSpoken = spoken*100+value, true
			continue
		}
		if value, only := onlyDigits(word); only {
			digits, sawDigits = value, true
			continue
		}
		// A word that is not part of a number means this run is prose.
		return 0, false
	}
	switch {
	case sawSpoken && level && spoken < 1000:
		// "flight level three four zero" is hundreds of feet.
		return spoken * 100, true
	case sawSpoken:
		return spoken, true
	case sawDigits && level && digits < 1000:
		return digits * 100, true
	case sawDigits:
		return digits, true
	default:
		return 0, false
	}
}

// numberWords are the digits said one at a time, which is how a radio says a
// number that is a label and how it says the thousands of an altitude.
var numberWords = map[string]int{
	"ZERO": 0, "ONE": 1, "TWO": 2, "THREE": 3, "TREE": 3, "FOUR": 4, "FOWER": 4,
	"FIVE": 5, "FIFE": 5, "SIX": 6, "SEVEN": 7, "EIGHT": 8, "NINE": 9, "NINER": 9,
}

// wholeNumberWords are the ones people say instead, and a model quoting a value
// back will use either.
var wholeNumberWords = map[string]int{
	"TEN": 10, "ELEVEN": 11, "TWELVE": 12, "THIRTEEN": 13, "FOURTEEN": 14,
	"FIFTEEN": 15, "SIXTEEN": 16, "SEVENTEEN": 17, "EIGHTEEN": 18, "NINETEEN": 19,
	"TWENTY": 20, "THIRTY": 30, "FORTY": 40, "FIFTY": 50, "SIXTY": 60,
	"SEVENTY": 70, "EIGHTY": 80, "NINETY": 90,
}

// onlyDigits reads a bare number.
func onlyDigits(word string) (int, bool) {
	if word == "" {
		return 0, false
	}
	value := 0
	for _, char := range word {
		if char < '0' || char > '9' {
			return 0, false
		}
		value = value*10 + int(char-'0')
		if value > 99_000_000 {
			return 0, false
		}
	}
	return value, true
}
