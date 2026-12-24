package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Sydney to Sanya, CCA858 filed no arrival into a field publishing twenty-five
// of them. Which one is this position's choice, and the tie-breaks are what
// make the same choice every time it is asked.

// An arrival is chosen for the runway in use, so one naming that runway beats
// one serving every runway, the common route beats a transition onto it, and
// then the name decides — so the choice does not depend on the order the
// published files happen to list them in.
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

// A transition the procedure does not publish as a segment of its own is not a
// way onto it, however the file happens to name it in the transition column.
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

// The entry point is the first fix on the path, and an arrival that begins on
// vectors is one an aircraft is not cleared direct onto.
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

// The route to an arrival the aircraft did not file is said the way a
// controller amends one: direct to the entry point, the arrival, and the
// runway. A Canadian controller says "recleared", and says the runway rather
// than a compass point (CAR 602.34; FAA JO 7110.65 4-7-1).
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
