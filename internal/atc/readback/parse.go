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
// The last object, and not the first. A model asked a yes/no question about two
// texts sometimes answers it twice: it emits an object, argues with itself in
// prose, and emits a corrected one. Both of the clearance readbacks this was
// found on did exactly that — the first object said the transponder code was
// wrong and quoted the same four digits as expected and as heard, the prose
// noticed, and the second object said correct.
//
// Taking the first object would have told a pilot who read their clearance back
// correctly to say it again. Taking everything between the first brace and the
// last, which is what this did, produced two objects with prose between them,
// failed to decode, and told them the same thing by a longer route. The model's
// answer is the one it finished on.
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
			// The answer disagrees with itself: it says a value came back wrong
			// and then quotes the same value twice. That is not a readback this
			// console can call incorrect — a role acting on it reissues a
			// clearance at a pilot who already read it back — and it is not one
			// it can call correct either, because the model did say something
			// was wrong. It is the third answer, which is what that answer is
			// for.
			return Verdict{Result: Unverified, Confidence: said.Confidence}
		}
		if !verdict.Missing {
			// A name that differs only the way a recogniser bends it is the
			// same name. This is the one place an "incorrect" may become
			// "correct", and only for letters in a name: a number that differs
			// is a different value whatever it is attached to.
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

// contradicts reports an "incorrect" that names no difference.
//
// Only for a value said differently, which is the case that carries both sides.
// A missing element quotes nothing as heard and is not self-contradictory.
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
// The words are the pilot's and not a difference. At CYYZ Ground rejected a
// taxi readback with expected "23" and heard "23 Delta Alpha Lima" — the hold
// short and the callsign after it — and Departure rejected a climb with
// expected "245" and heard "245 for Thailand", which was the heading and the
// fix TILAM as the transcriber wrote it. Both pilots had said the value. Like
// the other contradictions this turns "incorrect" into "say again" and never
// into "correct": a value with something beside it might be "23 left" for 23,
// and that is a question for the pilot, not a readback to accept.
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

// sameValue compares two spoken values the way the difference between them
// would have to be said: ignoring case and the spaces a model puts between
// digits it is reading out.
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
