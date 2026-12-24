package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A published procedure is read for the questions its identifier cannot
// answer. These are the ways the segments are put together into the path an
// aircraft flies, which is where a console can quietly lose fixes.

// dedki5 is the shape the package's own comment describes: a runway
// transition, a common route, an enroute transition, and a vectored leg with
// published fixes after it.
func dedki5() *contract.Procedure {
	return &contract.Procedure{
		Kind:          contract.ProcedureSID,
		Ident:         "DEDKI5",
		Runways:       []string{"33L"},
		RadarVectored: true,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentRunway, Transition: "RW33L", Runways: []string{"33L"}, Legs: []contract.ProcedureLeg{
				{Fix: "ROLLR", Path: "CF", CourseDeg: 327},
			}},
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
				{Fix: "VIVET", Path: "TF", CourseDeg: 300},
				{Fix: "DUVAK", Path: "TF", CourseDeg: 310},
			}},
			{Kind: contract.SegmentEnroute, Transition: "MIGLO", Legs: []contract.ProcedureLeg{
				{Path: "VM", CourseDeg: 345},
				{Fix: "PUTON", Path: "TF", CourseDeg: 350},
				{Fix: "DEDKI", Path: "IF", Role: contract.FixInitialApproach},
			}},
		},
	}
}

// beadey4 is the same procedure published in reverse: an arrival from its
// enroute transition down onto the runway.
func beadey4() *contract.Procedure {
	return &contract.Procedure{
		Kind:  contract.ProcedureSTAR,
		Ident: "BEDEY4",
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentRunway, Transition: "RW23", Runways: []string{"23"}, Legs: []contract.ProcedureLeg{
				{Fix: "BEDEY", Path: "IF"},
			}},
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
				{Fix: "ODENN", Path: "TF"},
				{Fix: "ROBBA", Path: "TF"},
			}},
			{Kind: contract.SegmentEnroute, Transition: "ARTON", Legs: []contract.ProcedureLeg{
				{Fix: "ARTON", Path: "TF"},
			}},
		},
	}
}

// fixesOf is every leg's fix in order, so a leg that ends on a heading rather
// than on a fix shows as an empty one — which is how a vector reads.
func fixesOf(legs []contract.ProcedureLeg) []string {
	fixes := make([]string, 0, len(legs))
	for _, leg := range legs {
		fixes = append(fixes, leg.Fix)
	}
	return fixes
}

// namedFixes are the fixes the path is flown to, the vectors set aside: they
// are legs too, and what follows one is where it rejoins.
func namedFixes(legs []contract.ProcedureLeg) []string {
	var fixes []string
	for _, leg := range legs {
		if leg.Fix != "" {
			fixes = append(fixes, leg.Fix)
		}
	}
	return fixes
}

func TestADepartureIsFlownOffTheRunwayAndOutToItsTransition(t *testing.T) {
	// Runway transition, then the common route, then the enroute transition.
	// Naming neither gives the common route alone, and naming one the
	// procedure does not publish contributes nothing rather than the wrong
	// segment.
	path := dedki5().Path("33L", "MIGLO")
	assert.Equal(t, []string{"ROLLR", "VIVET", "DUVAK", "PUTON", "DEDKI"}, namedFixes(path))

	nothing := dedki5().Path("", "")
	assert.Equal(t, []string{"VIVET", "DUVAK"}, namedFixes(nothing))

	// A runway written the way the file writes it, or in lower case with
	// padding, is the same runway. One the procedure is not published for
	// drops the runway leg rather than taking the transition's fixes with it.
	abbreviated := dedki5().Path("RW33L", " miglo ")
	assert.Equal(t, []string{"ROLLR", "VIVET", "DUVAK", "PUTON", "DEDKI"}, namedFixes(abbreviated))
	other := dedki5().Path("15R", "MIGLO")
	assert.Equal(t, []string{"VIVET", "DUVAK", "PUTON", "DEDKI"}, namedFixes(other))
	unknown := dedki5().Path("33L", "TUKIR")
	assert.Equal(t, []string{"ROLLR", "VIVET", "DUVAK"}, namedFixes(unknown))
}

func TestAnArrivalIsFlownTheOtherWayRound(t *testing.T) {
	// An arrival is flown from its enroute transition, along the common route
	// and down onto the runway. Read off a runway first it would take the
	// aircraft away from the field it is landing at.
	assert.Equal(t,
		[]string{"ARTON", "ODENN", "ROBBA", "BEDEY"},
		fixesOf(beadey4().Path("23", "ARTON")))
	assert.Equal(t, []string{"ODENN", "ROBBA"}, fixesOf(beadey4().Path("", "")))
}

func TestAnApproachIsFlownToItsMissedApproachPointAndNoFurther(t *testing.T) {
	// The approach transition, then the final segment, and the legs after the
	// missed approach point belong to MissedApproach rather than to the path:
	// a clearance to an approach is a clearance to land or to go around, and
	// the way out is said separately when it is needed.
	approach := &contract.Procedure{
		Kind:  contract.ProcedureApproach,
		Ident: "I07",
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "DEDKI", Legs: []contract.ProcedureLeg{
				{Fix: "DEDKI", Path: "TF"},
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "BAppy", Path: "HF"},
				{Fix: "PUBBU", Path: "CA", Role: contract.FixFinalApproach},
				{Path: "VM", CourseDeg: 70},
				{Fix: "BAKAL", Path: "IF", Missed: true},
				{Fix: "TUKIR", Path: "TF", Missed: true},
			}},
		},
	}

	path := approach.Path("", "DEDKI")
	assert.Equal(t, []string{"DEDKI", "BAppy", "PUBBU", ""}, fixesOf(path))

	missed := approach.MissedApproach()
	require.Len(t, missed, 2)
	assert.Equal(t, []string{"BAKAL", "TUKIR"}, fixesOf(missed))
}

func TestTheFixWhereTwoSegmentsMeetIsFlownOnce(t *testing.T) {
	// The joining fix is published at the end of one segment and again as the
	// start of the next. Flown twice it is a turn the chart does not publish.
	procedure := &contract.Procedure{
		Kind: contract.ProcedureApproach,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "DEDKI", Legs: []contract.ProcedureLeg{
				{Fix: "PUBBU", Path: "TF", Role: contract.FixInitialApproach},
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "PUBBU", Path: "CA", Role: contract.FixFinalApproach},
				{Fix: "BAKAL", Path: "IF"},
			}},
		},
	}

	path := procedure.Path("", "DEDKI")
	require.Len(t, path, 2)
	assert.Equal(t, []string{"PUBBU", "BAKAL"}, fixesOf(path))

	// Where the first segment published no role for the fix, the joining one's
	// is kept rather than the fix arriving with nothing said about it.
	unnamed := &contract.Procedure{
		Kind: contract.ProcedureApproach,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "DEDKI", Legs: []contract.ProcedureLeg{
				{Fix: "PUBBU", Path: "TF"},
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "PUBBU", Path: "CA", Role: contract.FixFinalApproach},
			}},
		},
	}
	joined := unnamed.Path("", "DEDKI")
	require.Len(t, joined, 1)
	assert.Equal(t, contract.FixFinalApproach, joined[0].Role)
}

func TestAVectorIsTheHeadingPublishedAndTheFixAfterIt(t *testing.T) {
	// DEDKI5 off 33L is heading 327 to ROLLR, heading 345 on vectors, then
	// VIVET, DUVAK, PUTON and DEDKI. A console that knew only the identifier
	// turned the aircraft toward MIGLO and cut four published fixes out.
	heading, rejoin, found := dedki5().VectorSegment("33L", "MIGLO")
	require.True(t, found)
	assert.Equal(t, 345, heading)
	assert.Equal(t, "PUTON", rejoin)

	// The vector leg is itself a leg of the path, with no fix of its own. It
	// is not dropped for want of a name: what comes after it is where the
	// aircraft rejoins, and VectorSegment has to be able to reach it.
	path := dedki5().Path("33L", "MIGLO")
	require.Len(t, path, 6)
	assert.True(t, path[3].Vectored())
	assert.Empty(t, path[3].Fix)

	// Ottawa's CYOW4 is vectors and nothing after them: the heading is what
	// the file publishes and the rejoin is empty, not some later segment's fix
	// the aircraft was never cleared to.
	cyow4 := &contract.Procedure{
		Kind:          contract.ProcedureSID,
		Ident:         "CYOW4",
		RadarVectored: true,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
				{Path: "VM", CourseDeg: 130},
			}},
		},
	}
	heading, rejoin, found = cyow4.VectorSegment("", "")
	require.True(t, found)
	assert.Equal(t, 130, heading)
	assert.Empty(t, rejoin)
}

func TestAProcedureWithNoVectorSaysSoRatherThanGivingAHeading(t *testing.T) {
	// A console handed found=false has no heading to turn to, and a zero
	// heading read as north is a turn away from the field. Being told there is
	// no vector is the difference between saying "stand by" and turning.
	enrouteOnly := &contract.Procedure{
		Kind: contract.ProcedureSID,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Legs: []contract.ProcedureLeg{
				{Fix: "PUTON", Path: "TF"},
				{Fix: "DEDKI", Path: "IF"},
			}},
		},
	}
	_, _, found := enrouteOnly.VectorSegment("", "")
	assert.False(t, found)

	empty := &contract.Procedure{Ident: "I07"}
	_, _, found = empty.VectorSegment("", "")
	assert.False(t, found, "a procedure with no segments has no vector")

	// A segment the console cannot place — no kind the reading knows — is not
	// flown. Its vector is invisible rather than guessed at.
	unplaced := &contract.Procedure{
		Kind: contract.ProcedureSID,
		Segments: []contract.ProcedureSegment{
			{Legs: []contract.ProcedureLeg{{Path: "VM", CourseDeg: 130}}},
		},
	}
	_, _, found = unplaced.VectorSegment("", "")
	assert.False(t, found)
}

func TestAMissedApproachIsOnlyPublishedByAnApproach(t *testing.T) {
	// A departure or an arrival has no missed approach point, and an approach
	// that publishes none has none either. Either way the answer is nothing
	// rather than the whole procedure, which would send the aircraft somewhere.
	assert.Empty(t, dedki5().MissedApproach())

	empty := &contract.Procedure{Ident: "I07"}
	assert.Empty(t, empty.MissedApproach())

	// The legs are found wherever the final segment sits in the list, and the
	// first segment that publishes any is the one the aircraft is given.
	scattered := &contract.Procedure{
		Kind: contract.ProcedureApproach,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "PUBBU", Path: "CA"},
			}},
			{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "BAKAL", Path: "IF", Missed: true},
				{Fix: "TUKIR", Path: "TF", Missed: true},
			}},
		},
	}
	missed := scattered.MissedApproach()
	require.Len(t, missed, 2)
	assert.Equal(t, []string{"BAKAL", "TUKIR"}, fixesOf(missed))
}

func TestAProcedureIsPublishedForTheRunwaysItNames(t *testing.T) {
	// A great many arrivals are published for every runway: the file says ALL
	// in the runway transition column rather than naming them, and that is
	// every runway the field has.
	all := &contract.Procedure{Ident: "BEDEY4", AllRunways: true}
	assert.True(t, all.Serves("23"))
	assert.True(t, all.Serves("rw 05 left"))
	// Published for every runway is not published for a word that names no
	// runway: "the active" reduces to nothing, and nothing is compared against
	// nothing rather than matched.
	assert.False(t, all.Serves("anything"))
	assert.False(t, all.Serves(""))

	named := &contract.Procedure{Ident: "DEDKI5", Runways: []string{"33L", "15R"}}
	assert.True(t, named.Serves("33L"))
	assert.True(t, named.Serves("RW33L"))
	assert.True(t, named.Serves(" 33l "))
	assert.True(t, named.Serves("15R"))
	assert.False(t, named.Serves("33R"), "the parallel is a different runway")
	assert.False(t, named.Serves("23"))

	// Nothing named is no runway, and a procedure that names no runway serves
	// none: the transition column saying ALL is what publishes it for all.
	assert.False(t, named.Serves(""))
	assert.False(t, named.Serves("  "))
	unnamed := &contract.Procedure{Ident: "X"}
	assert.False(t, unnamed.Serves("23"))
}

func TestALegThatEndsWithoutAPublishedFixIsARadarVector(t *testing.T) {
	// VM and FM are the paths that end at a manual termination or a fly-by
	// with no fix, which is what "and then ATC will tell you" means on the
	// chart. Which phraseology is legal turns on it, so it is read off the
	// path and not guessed.
	for _, path := range []string{"VM", "FM"} {
		leg := contract.ProcedureLeg{Path: path}
		assert.True(t, leg.Vectored(), path)
	}
	for _, path := range []string{"IF", "TF", "DF", "CF", "CA", "HA", "HF", "VA", "CD", "af"} {
		leg := contract.ProcedureLeg{Path: path}
		assert.False(t, leg.Vectored(), path)
	}
}

func TestTheRoleOfAFixIsReadOutOfItsDescriptionCode(t *testing.T) {
	// ARINC 424 5.17: the fourth character of the waypoint description code
	// says what the fix is to the approach. A fix the console cannot place in
	// the approach names no role, which is not the same as naming one.
	tests := []struct {
		code byte
		want contract.FixRole
	}{
		{'A', contract.FixInitialApproach},
		{'C', contract.FixInitialApproach},
		{'D', contract.FixInitialApproach},
		{'B', contract.FixIntermediate},
		{'I', contract.FixFinalApproachCourse},
		{'F', contract.FixFinalApproach},
		{'M', contract.FixMissedApproachPoint},
		{'H', contract.FixHolding},
		{'X', ""},
		{'0', ""},
		{'a', ""},
		{' ', ""},
	}
	for _, test := range tests {
		assert.Equal(t, test.want, contract.FixRoleOf(test.code), string(test.code))
	}
}

func TestARunwayTransitionPublishedForEveryRunwayIsTheOneAskedFor(t *testing.T) {
	// A departure published for every runway names ALL rather than each end.
	// It is still the runway asked for that flies it, and a caller that names
	// no runway gets the common route rather than a runway chosen for it.
	procedure := &contract.Procedure{
		Kind: contract.ProcedureSID,
		Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentRunway, Transition: "ALL", Legs: []contract.ProcedureLeg{
				{Fix: "ROLLR", Path: "CF", CourseDeg: 327},
			}},
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
				{Fix: "VIVET", Path: "TF"},
			}},
		},
	}
	assert.Equal(t, []string{"ROLLR", "VIVET"}, fixesOf(procedure.Path("15R", "")))
	assert.Equal(t, []string{"VIVET"}, fixesOf(procedure.Path("", "")))
}
