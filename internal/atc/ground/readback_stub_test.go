package ground_test

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Scenarios in this package prove Ground's policy, not a language model's
// reading of English, so these stubs state what the shared readback check
// concluded. Whether the model reaches that conclusion from real transmissions
// is tested in the readback package and by make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackCorrectly is a correct readback, the default for scenarios about what
// happens afterwards.
func readBackCorrectly() readbackVerdict { return scenario.ReadBackCorrectly() }

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}

// leftOut is a pilot who did not say a required element at all, which
// controllers treat differently from readBackWrongly.
func leftOut(element, expected string) readbackVerdict {
	return scenario.ReadBackWithout(element, expected)
}

// answerReadback replies to the shared readback check and reports whether it
// did. It leaves every other model call to the caller's stub, so a readback
// check never consumes a turn from a scenario's sequence of judgements.
func answerReadback(request contract.ModelRequest, verdict readbackVerdict) (contract.ModelResponse, bool) {
	return scenario.AnswerReadback(request, verdict)
}
