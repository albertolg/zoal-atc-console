package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// When an aircraft files no arrival, this position chooses one, and the
// tie-breaks make it choose the same one every time.

// An arrival naming the runway in use is preferred to one serving every runway,
// then the common route to a transition onto it, and then the name decides. The
// choice does not depend on the order in the published files.
func TestTwoWaysInThatCostTheSameAreBrokenDeterministically(t *testing.T) {
	naming := contract.Procedure{Ident: "DABU1", Runways: []string{"16"}}
	every := contract.Procedure{Ident: "ABAKI1", AllRunways: true}
	const runway = "16"

	none := routedArrival{}
	assert.True(t, preferred(routedArrival{procedure: every}, none, runway),
		"with nothing chosen yet, anything is better")

	assert.True(t, preferred(routedArrival{procedure: naming}, routedArrival{procedure: every}, runway),
		"the arrival naming the runway in use")
	assert.False(t, preferred(routedArrival{procedure: every}, routedArrival{procedure: naming}, runway),
		"and not the one serving every runway")

	common := routedArrival{procedure: every}
	joined := routedArrival{procedure: every, transition: "DABUK"}
	assert.True(t, preferred(common, joined, runway), "the common route before a transition onto it")
	assert.False(t, preferred(joined, common, runway))

	earlier := routedArrival{procedure: contract.Procedure{Ident: "ABAKI1"}}
	later := routedArrival{procedure: contract.Procedure{Ident: "DABU1"}}
	assert.True(t, preferred(earlier, later, runway), "then the name, so the answer is repeatable")
	assert.False(t, preferred(later, earlier, runway))

	assert.True(t, preferred(routedArrival{procedure: contract.Procedure{Ident: "DABU1"}, transition: "A"},
		routedArrival{procedure: contract.Procedure{Ident: "DABU1"}, transition: "B"}, runway),
		"one arrival, two transitions: the transition decides")
}

// A transition counts as a way onto the procedure only when the procedure
// publishes it as a segment, whatever the file's transition column says.
func TestATransitionIsOnlyAWayOnWhenTheProcedurePublishesIt(t *testing.T) {
	published := contract.Procedure{Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentCommon},
		{Kind: contract.SegmentEnroute, Transition: "DABUK"},
		{Kind: contract.SegmentRunway, Transition: "RW16"},
	}}
	assert.True(t, beginsWith(published, "DABUK"))
	assert.True(t, beginsWith(published, "dabuk"), "the file and the pilot disagree about case")
	assert.False(t, beginsWith(published, "RW16"), "a runway transition is not an enroute one")
	assert.False(t, beginsWith(published, "NOTPUB"), "nothing published, no way on")
	assert.False(t, beginsWith(contract.Procedure{}, "DABUK"))
}

// The entry point is the first fix on the path. An arrival that begins on
// vectors has none to be cleared direct to.
func TestTheEntryPointIsTheFirstFixAndVectorsAreNotOne(t *testing.T) {
	assert.Equal(t, "DABUK", firstFix([]contract.ProcedureLeg{
		{Path: "TF"}, {Fix: "DABUK", Path: "TF"}, {Fix: "TICAT", Path: "TF"},
	}))
	assert.Equal(t, "", firstFix([]contract.ProcedureLeg{{Path: "TF"}, {Path: "VM"}}), "no fix at all")
	assert.Equal(t, "", firstFix(nil))

	assert.True(t, leadsWithVectors([]contract.ProcedureLeg{{Path: "VM"}}))
	assert.True(t, leadsWithVectors([]contract.ProcedureLeg{{Path: "FM"}}))
	assert.False(t, leadsWithVectors([]contract.ProcedureLeg{{Fix: "DABUK", Path: "TF"}}))
	assert.False(t, leadsWithVectors(nil), "nothing to lead with")
}

// An arrival the aircraft did not file is cleared as an amended route: direct
// to the entry point, the arrival, and the landing direction (FAA JO 7110.65
// 4-7-1). A Canadian controller says "recleared" and names the runway instead
// of the direction.
func TestAnAssignedArrivalIsSaidAsAClearance(t *testing.T) {
	field := contract.Airport{ICAO: "ZYSN", Country: "CHN"}
	routed := routedArrival{procedure: contract.Procedure{Ident: "DABU1"}, entry: "DABUK"}

	assert.Equal(t, "TEST123, cleared direct DABUK, DABU one arrival.",
		said(routedArrivalWords("TEST123", routed, field, "", false)))

	assert.Equal(t, "TEST123, cleared direct DABUK, DABU one arrival, landing east.",
		said(routedArrivalWords("TEST123", routedArrival{procedure: contract.Procedure{Ident: "DABU1"},
			transition: "DABUK", entry: "DABUK"}, field, "09", false)),
		"a transition of the same name as the entry point is not said twice")

	assert.Equal(t, "TEST123, cleared direct DABUK, DABU one arrival, ABAKI transition, landing east.",
		said(routedArrivalWords("TEST123", routedArrival{procedure: contract.Procedure{Ident: "DABU1"},
			transition: "ABAKI", entry: "DABUK"}, field, "09", false)))

	canadian := contract.Airport{ICAO: "CYYZ", Country: "CAN"}
	assert.Equal(t, "TEST123, recleared direct DABUK, DABU one arrival, expect runway zero niner left.",
		said(routedArrivalWords("TEST123", routed, canadian, "09L", true)),
		"a Canadian centre reclears, and names the runway rather than a compass point")
}
