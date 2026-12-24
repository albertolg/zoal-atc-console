package delivery_test

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Scenarios in this package prove Delivery's policy, not a language model's
// reading of English. The shared readback check is a model call like any other,
// so these say what it concluded and let the scenario be about what Delivery did
// next. Whether the model can actually reach that conclusion from real
// transmissions is a different question, asked by the readback package's own
// tests and by make test-model.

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
// model call alone. It reports whether it answered, so a stub can hand the rest
// to whatever it was already doing — and so a readback never consumes a turn
// from a scenario's sequence of judgements.
func answerReadback(request contract.ModelRequest, verdict readbackVerdict) (contract.ModelResponse, bool) {
	return scenario.AnswerReadback(request, verdict)
}
