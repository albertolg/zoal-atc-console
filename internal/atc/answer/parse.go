package answer

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// reading is the model's JSON, before the gate and the sheet are applied to it.
type reading struct {
	Facts      []string `json:"facts"`
	Unable     string   `json:"unable"`
	Confidence float64  `json:"confidence"`
}

// parse reads the answer out of whatever the model wrote around it.
//
// The last object rather than the first, which is the lesson `readback` paid
// for and this inherits rather than rediscovering: a model asked to reason
// about a hard case emits an object, argues with itself, and emits a corrected
// one. Here it matters more than there, because this is the one task in the
// console that is asked to reason, so prose around the answer is the expected
// shape of a reply and not an anomaly.
//
// Nothing is repaired. An object that is not valid JSON is Unanswered, which is
// a pilot being asked for their request rather than a fact nobody chose.
func parse(text string, offered map[string]Fact, lookups map[string]Lookup) Answer {
	said, found := lastObject(text)
	if !found {
		return Answer{Result: Unanswered}
	}
	if said.Confidence < minimumConfidence || said.Confidence > 1 {
		// Outside the range is a model answering a different question from the
		// one it was asked, and is treated as not knowing rather than as a
		// reading to salvage.
		return Answer{Result: Unanswered, Confidence: said.Confidence}
	}

	kept, calls := keep(said.Facts, offered, lookups)
	reason := strings.TrimSpace(said.Unable)
	if len(kept) > 0 || len(calls) > 0 {
		// A model that names facts and fills "unable" as well has described
		// something it decided it could answer anyway. The facts are the
		// answer; the leftover prose is not recorded as a refusal, because a
		// role reading it would report both an answer and an inability.
		return Answer{Result: Answered, Keys: kept, Calls: calls, Confidence: said.Confidence}
	}
	if reason != "" {
		return Answer{Result: Elsewhere, Reason: reason, Confidence: said.Confidence}
	}
	// It named no fact and said nothing about why. That is not a pilot who
	// wanted nothing; it is an answer with no content, and the honest reading
	// of it is that the console does not know.
	//
	// It is also what a model naming only keys nobody offered comes to, which
	// is deliberate: dropping an invented key and then reporting "they wanted
	// nothing on the list" would be putting a conclusion on the record that
	// rests on a key this console never had.
	return Answer{Result: Unanswered, Confidence: said.Confidence}
}

// lastObject is the last object in the provider's reply that reads as this
// schema, because the model's answer is the one it finished on.
func lastObject(text string) (reading, bool) { return lastOf[reading](text) }

// lastOf is lastObject for any schema, so the explanation is read the same way
// as the answer.
func lastOf[T any](text string) (T, bool) {
	objects := contract.JSONObjects(text)
	for _, object := range slices.Backward(objects) {
		if candidate, ok := decode[T](object); ok {
			return candidate, true
		}
	}
	var none T
	return none, false
}

// decode reads one candidate object strictly.
//
// Unknown fields are refused rather than ignored. A reply carrying a key this
// schema does not have is a model answering some other question — or the
// reasoning leaking into the object — and neither is an answer to act on.
func decode[T any](object string) (T, bool) {
	decoder := json.NewDecoder(bytes.NewBufferString(object))
	decoder.DisallowUnknownFields()
	var candidate T
	if err := decoder.Decode(&candidate); err != nil {
		var none T
		return none, false
	}
	return candidate, true
}
