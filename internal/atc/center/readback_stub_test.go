package center_test

import "github.com/x-z7a/zoal-atc-console/test/scenario"

// Scenarios in this package test Center's policy, not a model's reading of
// English, so each states what the shared readback check concluded. Whether a
// model reaches that conclusion from real transmissions is tested by the
// readback package and by make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackCorrectly is a readback with nothing wrong in it.
func readBackCorrectly() readbackVerdict { return scenario.ReadBackCorrectly() }

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}
