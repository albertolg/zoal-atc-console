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
// It takes the last object, not the first: this task is allowed to reason, and
// a model that corrects itself emits an object, argues, and emits another.
// Nothing is repaired; an object that is not valid JSON is Unanswered.
func parse(text string, offered map[string]Fact, lookups map[string]Lookup) Answer {
	said, found := lastObject(text)
	if !found {
		return Answer{Result: Unanswered}
	}
	if said.Confidence < minimumConfidence || said.Confidence > 1 {
		// Above 1 the model did not follow the schema, which is treated as not
		// knowing.
		return Answer{Result: Unanswered, Confidence: said.Confidence}
	}

	kept, calls := keep(said.Facts, offered, lookups)
	reason := strings.TrimSpace(said.Unable)
	if len(kept) > 0 || len(calls) > 0 {
		// A model that names facts and fills "unable" as well has still
		// answered, so the prose is dropped rather than recorded as a refusal.
		return Answer{Result: Answered, Keys: kept, Calls: calls, Confidence: said.Confidence}
	}
	if reason != "" {
		return Answer{Result: Elsewhere, Reason: reason, Confidence: said.Confidence}
	}
	// It named no offered fact and gave no reason, so the console does not know
	// what the pilot wanted. A model naming only invented keys also ends here:
	// reporting that the pilot wanted nothing on the list would rest on a key
	// this console never offered.
	return Answer{Result: Unanswered, Confidence: said.Confidence}
}

// lastObject is the last object in the reply that reads as this schema, because
// the model's answer is the one it finished on.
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

// decode reads one candidate object strictly. Unknown fields are refused,
// because a reply carrying one is not an answer to this question.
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
