package delivery_test

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Scenarios in this package prove Delivery's policy, so these stubs state what
// the shared readback check concluded. Whether the model reaches that
// conclusion from real transmissions is covered by the readback package's tests
// and make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackCorrectly is the default. Most scenarios here are about what happens
// after a good readback, so they do not have to say so.
func readBackCorrectly() readbackVerdict { return scenario.ReadBackCorrectly() }

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}

// leftOut is a pilot who did not say a required element at all. It is a
// different answer from readBackWrongly and controllers treat it differently.
func leftOut(element, expected string) readbackVerdict {
	return scenario.ReadBackWithout(element, expected)
}

// answerReadback replies to the shared readback check and leaves every other
// model call alone. It reports whether it answered, so that a readback never
// consumes a turn from a scenario's sequence of judgements.
func answerReadback(request contract.ModelRequest, verdict readbackVerdict) (contract.ModelResponse, bool) {
	return scenario.AnswerReadback(request, verdict)
}
