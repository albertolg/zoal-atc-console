package readback

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// answer is the model's JSON, before the confidence gate is applied to it.
type answer struct {
	Verdict    string  `json:"verdict"`
	Confidence float64 `json:"confidence"`
	Element    string  `json:"element"`
	Expected   string  `json:"expected"`
	Heard      string  `json:"heard"`
	Missing    bool    `json:"missing"`
}

// parse reads the verdict out of whatever the model wrote around it.
//
// It takes the last object, not the first. A model sometimes emits an object,
// argues with itself in prose, and emits a corrected one, and its answer is the
// one it finished on. Decoding everything from the first brace to the last
// would fail on such a reply.
func parse(text string) Verdict {
	said, answered := lastAnswer(text)
	if !answered {
		return Verdict{Result: Unverified}
	}
	if said.Confidence < minimumConfidence {
		return Verdict{Result: Unverified, Confidence: said.Confidence}
	}
	verdict := Verdict{
		Confidence: said.Confidence,
		Element:    strings.TrimSpace(said.Element),
		Expected:   strings.TrimSpace(said.Expected),
		Heard:      strings.TrimSpace(said.Heard),
		Missing:    said.Missing,
	}
	switch strings.ToLower(strings.TrimSpace(said.Verdict)) {
	case string(Correct):
		verdict.Result = Correct
		// Nothing is wrong, so nothing is named. A model that fills these in
		// alongside "correct" is describing a difference it decided did not
		// matter, and a role must not put it on the radio.
		verdict.Element, verdict.Expected, verdict.Heard, verdict.Missing = "", "", "", false
	case string(Incorrect):
		if contradicts(verdict) {
			// The answer calls a value wrong and quotes the same value twice.
			// Treating it as incorrect would reissue an instruction the pilot
			// may have read back, and treating it as correct would ignore the
			// model's doubt, so it is unverified.
			return Verdict{Result: Unverified, Confidence: said.Confidence}
		}
		if !verdict.Missing {
			// A name that differs only the way a recogniser bends it is the
			// same name. This is the one place an "incorrect" may become
			// "correct", and only for letters in a name: a different number is
			// a different value whatever it is attached to.
			switch compareNames(verdict.Expected, verdict.Heard) {
			case sameName:
				return Verdict{Result: Correct, Confidence: said.Confidence}
			case nearName:
				return Verdict{Result: Unverified, Confidence: said.Confidence}
			default:
				slog.Default().Error("unexpected verdict", "expected", verdict.Expected, "actual", verdict.Heard)
			}
		}
		verdict.Result = Incorrect
	default:
		verdict.Result = Unverified
	}
	return verdict
}

// lastAnswer is the final object in the text that decodes and states a verdict.
func lastAnswer(text string) (answer, bool) {
	candidates := contract.JSONObjects(text)
	for _, candidate := range slices.Backward(candidates) {
		var said answer
		if err := json.Unmarshal([]byte(candidate), &said); err != nil {
			continue
		}
		if strings.TrimSpace(said.Verdict) == "" {
			continue
		}
		return said, true
	}
	return answer{}, false
}

// contradicts reports an "incorrect" that names no difference. It applies only
// to a value said differently, which carries both sides. A missing element
// quotes nothing as heard and is not self-contradictory.
func contradicts(verdict Verdict) bool {
	if verdict.Missing || verdict.Expected == "" {
		return false
	}
	return sameValue(verdict.Expected, verdict.Heard) ||
		sameNumber(verdict.Expected, verdict.Heard) ||
		containsValue(verdict.Expected, verdict.Heard)
}

// containsValue reports a heard value that has the expected one in it, whole,
// with other words beside it.
//
// The other words are usually the pilot's next ones, such as "23 Delta Alpha
// Lima" for a hold short of 23 followed by the callsign. The result is "say
// again" and never "correct", because the extra words may matter: "23 left" is
// not 23.
func containsValue(expected, heard string) bool {
	want := words(expected)
	got := words(heard)
	if len(want) == 0 || len(got) <= len(want) {
		return false
	}
	for start := 0; start+len(want) <= len(got); start++ {
		if equalWords(got[start:start+len(want)], want) {
			return true
		}
	}
	number, isNumber := spokenNumber(expected)
	if !isNumber {
		return false
	}
	for _, segment := range segments(heard) {
		for start := range segment {
			for end := start + 1; end <= len(segment) && end-start <= 4; end++ {
				if found, ok := numberIn(segment[start:end]); ok && found == number {
					return true
				}
			}
		}
	}
	return false
}

// words is a value as its words, whatever punctuation was between them.
func words(value string) []string {
	var all []string
	for _, segment := range segments(value) {
		all = append(all, segment...)
	}
	return all
}

func equalWords(a, b []string) bool {
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// sameValue compares two spoken values ignoring case and the spaces a model
// puts between digits it is reading out.
func sameValue(expected, heard string) bool {
	return strings.EqualFold(squeeze(expected), squeeze(heard))
}

func squeeze(value string) string {
	var out strings.Builder
	for _, char := range value {
		if unicode.IsSpace(char) || char == '-' || char == '.' {
			continue
		}
		out.WriteRune(char)
	}
	return out.String()
}
