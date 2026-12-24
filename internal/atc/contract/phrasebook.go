package contract

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
)

// Phrasebook is a role's other ways of saying a sentence that carries no
// instruction: "roger", "stand by", "say again", the "good day" after a
// frequency change.
//
// Every value a pilot acts on is still built by the role's own phraseology,
// in the state's wording, and none of it is varied: a clearance, a level, a
// heading or a speed is the exact phrase its order prescribes, because that
// phrase is what makes it unambiguous. A phrasebook only matches a whole
// transmission against a sentence the role wrote down and says it one of the
// ways the role wrote down beside it. What a placeholder captured is carried
// across untouched, and an alternative may hold no digit of its own, so no
// variant can add or change a number.
//
// Which alternative is said is chosen from the transmission's own ID, never at
// random: a reclaimed turn republishes the same words, a replay says what the
// first flight said, and a test reads the same sentence every run.
//
// It holds no role vocabulary and authorizes nothing: the role writes the
// sentences, and the book hands back one of them.
type Phrasebook struct {
	phrases []phrase
}

type phrase struct {
	pattern  *regexp.Regexp
	variants []string
}

var placeholder = regexp.MustCompile(`\{([1-9])\}`)

// ParsePhrasebook reads a role's book. Each entry is a sentence as the role
// says it today, on a line of its own, followed by its alternatives, each on a
// line beginning "= ". Placeholders {1} to {9} in the sentence stand for
// whatever the role put there, and an alternative uses the same ones. Lines
// beginning "#" and blank lines are ignored.
//
//	contact {1}.
//	= contact {1}, good day.
func ParsePhrasebook(text string) (Phrasebook, error) {
	var book Phrasebook
	for number, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if alternative, ok := strings.CutPrefix(line, "= "); ok {
			if len(book.phrases) == 0 {
				return Phrasebook{}, fmt.Errorf("phrasebook line %d: an alternative before any sentence", number+1)
			}
			current := &book.phrases[len(book.phrases)-1]
			if err := checkAlternative(current.variants[0], alternative); err != nil {
				return Phrasebook{}, fmt.Errorf("phrasebook line %d: %w", number+1, err)
			}
			current.variants = append(current.variants, alternative)
			continue
		}
		pattern, err := sentencePattern(line)
		if err != nil {
			return Phrasebook{}, fmt.Errorf("phrasebook line %d: %w", number+1, err)
		}
		book.phrases = append(book.phrases, phrase{pattern: pattern, variants: []string{line}})
	}
	return book, nil
}

// MustPhrasebook is ParsePhrasebook for a book embedded in the binary, where a
// mistake is the build's and not the pilot's.
func MustPhrasebook(text string) Phrasebook {
	book, err := ParsePhrasebook(text)
	if err != nil {
		panic(err)
	}
	return book
}

// Vary says a transmission one of the ways its book allows: the words after
// "callsign, " matched whole against each sentence, and one of that sentence's
// alternatives, the sentence itself among them, chosen by the seed. Anything
// the book does not hold is returned as it was.
func (b *Phrasebook) Vary(seed, callsign, text string) string {
	callsign = strings.TrimSpace(callsign)
	if callsign == "" {
		return text
	}
	words, addressed := strings.CutPrefix(text, callsign+", ")
	if !addressed {
		return text
	}
	return callsign + ", " + b.VaryWords(seed, words)
}

// VaryWords selects an alternative for an exact phrase without an address.
func (b *Phrasebook) VaryWords(seed, words string) string {
	for _, phrase := range b.phrases {
		match := phrase.pattern.FindStringSubmatch(words)
		if match == nil || len(phrase.variants) < 2 {
			continue
		}
		chosen := phrase.variants[pick(seed, phrase.variants[0], len(phrase.variants))]
		said := placeholder.ReplaceAllStringFunc(chosen, func(token string) string {
			index, _ := strconv.Atoi(token[1:2])
			return match[index]
		})
		return said
	}
	return words
}

// Said is an outcome with its transmission said the book's way, chosen by
// the transmission's ID and addressed to the flight's written callsign.
func (b *Phrasebook) Said(input Input, outcome Outcome) Outcome {
	if outcome.Transmission == nil {
		return outcome
	}
	transmission := *outcome.Transmission
	transmission.Text = b.Vary(transmission.ID, input.Flight.Callsign, transmission.Text)
	outcome.Transmission = &transmission
	return outcome
}

// Sentences is every sentence the book holds, as the role says it today.
func (b *Phrasebook) Sentences() []string {
	out := make([]string, 0, len(b.phrases))
	for _, phrase := range b.phrases {
		out = append(out, phrase.variants[0])
	}
	return out
}

func pick(seed, sentence string, count int) int {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(seed))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write([]byte(sentence))
	return int(hash.Sum32() % uint32(count))
}

// sentencePattern is a sentence as a whole-transmission match, each
// placeholder capturing whatever the role said there, up to a comma: a
// placeholder stands for one element, a position or a frequency, and never
// for a second instruction said after it, so "contact {1}." matches "contact
// Tower one one eight point seven." and not one with a hold short behind it.
func sentencePattern(sentence string) (*regexp.Regexp, error) {
	var expression strings.Builder
	expression.WriteString("^")
	last, seen := 0, map[string]bool{}
	for _, at := range placeholder.FindAllStringSubmatchIndex(sentence, -1) {
		expression.WriteString(regexp.QuoteMeta(sentence[last:at[0]]))
		number := sentence[at[2]:at[3]]
		if seen[number] {
			return nil, fmt.Errorf("placeholder {%s} used twice in %q", number, sentence)
		}
		if want := strconv.Itoa(len(seen) + 1); number != want {
			return nil, fmt.Errorf("placeholders in %q must be numbered in order: found {%s}, want {%s}", sentence, number, want)
		}
		seen[number] = true
		expression.WriteString("([^,]+?)")
		last = at[1]
	}
	expression.WriteString(regexp.QuoteMeta(sentence[last:]))
	expression.WriteString("$")
	return regexp.Compile(expression.String())
}

// checkAlternative refuses an alternative that could say something the
// sentence did not: a placeholder the sentence has no value for, one of its
// values dropped, or a number of its own.
func checkAlternative(sentence, alternative string) error {
	want := map[string]bool{}
	for _, match := range placeholder.FindAllStringSubmatch(sentence, -1) {
		want[match[1]] = true
	}
	got := map[string]bool{}
	for _, match := range placeholder.FindAllStringSubmatch(alternative, -1) {
		if !want[match[1]] {
			return fmt.Errorf("alternative %q uses {%s}, which %q does not capture", alternative, match[1], sentence)
		}
		got[match[1]] = true
	}
	for number := range want {
		if !got[number] {
			return fmt.Errorf("alternative %q drops {%s} of %q", alternative, number, sentence)
		}
	}
	literal := placeholder.ReplaceAllString(alternative, "")
	if strings.ContainsAny(literal, "0123456789") {
		return fmt.Errorf("alternative %q says a number of its own", alternative)
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(literal), func(r rune) bool {
		return (r < 'a' || r > 'z') && r != '-'
	}) {
		if numberWords[word] {
			return fmt.Errorf("alternative %q says a number of its own, %q", alternative, word)
		}
	}
	return nil
}

// numberWords are the words a number is said in on the radio, ICAO's
// pronunciations among them. "One" is one of them, so "stand by one" is not
// in any book: on the radio a digit is a digit.
var numberWords = map[string]bool{
	"zero": true, "one": true, "two": true, "three": true, "tree": true, "four": true, "fower": true,
	"five": true, "fife": true, "six": true, "seven": true, "eight": true, "nine": true, "niner": true,
	"ten": true, "eleven": true, "twelve": true, "twenty": true, "thirty": true, "forty": true,
	"fifty": true, "sixty": true, "seventy": true, "eighty": true, "ninety": true,
	"hundred": true, "thousand": true, "decimal": true, "point": true,
}
