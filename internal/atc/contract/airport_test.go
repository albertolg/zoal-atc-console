package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Procedures are answered for the runway end the pilot named, however they said
// it.
func TestAFieldAnswersForTheEndThePilotNamed(t *testing.T) {
	field := &contract.Airport{
		ICAO: "CYYZ",
		Procedures: []contract.Procedure{
			{Ident: "BEDEY4", Kind: contract.ProcedureSTAR, Runways: []string{"05", "06R"}},
			{Ident: "DEDKI5", Kind: contract.ProcedureSID, Runways: []string{"05", "06L"}},
			{Ident: "I05", Kind: contract.ProcedureApproach, Runways: []string{"05"}},
			{Ident: "I23", Kind: contract.ProcedureApproach, AllRunways: true},
		},
	}

	// A runway named the way a pilot says it is the end the field published. An
	// arrival to the same runway is not an approach.
	assert.Equal(t, []string{"I05", "I23"}, idents(field.Approaches("RWY 05")))
	assert.Equal(t, []string{"DEDKI5"}, idents(field.Departures("05")))

	// The parallel is another runway, so only the approach published for every
	// runway answers.
	assert.Equal(t, []string{"I23"}, idents(field.Approaches("06R")))
	assert.Empty(t, field.Departures("06R"))

	// Nothing named is no end, and not even an approach published for every
	// runway answers to it.
	assert.Empty(t, field.Approaches(""))
	assert.Empty(t, field.Departures(""))
	assert.Empty(t, field.Approaches("anything"))
}

func idents(procedures []contract.Procedure) []string {
	out := make([]string, 0, len(procedures))
	for _, procedure := range procedures {
		out = append(out, procedure.Ident)
	}
	return out
}

func TestALocalizerIsFoundByTheEndItServes(t *testing.T) {
	// An LDA's course does not run down the centreline, so the localizer's own
	// course is read rather than the runway's.
	field := &contract.Airport{Localizers: []contract.Localizer{
		{Runway: "05", Ident: "I-CYY", CourseTrueDeg: 54},
		{Runway: "23", Ident: "I-CYZ", CourseTrueDeg: 234, GlideslopeDeg: 3},
	}}

	localizer, found := field.LocalizerFor("RWY 05")
	require.True(t, found)
	assert.Equal(t, "I-CYY", localizer.Ident)
	assert.InDelta(t, 54, localizer.CourseTrueDeg, 0.001)

	localizer, found = field.LocalizerFor("23")
	require.True(t, found)
	assert.InDelta(t, 3, localizer.GlideslopeDeg, 0.001)

	_, found = field.LocalizerFor("06")
	assert.False(t, found, "a runway with no published localizer has none")
	_, found = field.LocalizerFor("")
	assert.False(t, found)
}

func TestAFlightLevelIsSaidOnlyWhereAFieldPublishesOne(t *testing.T) {
	// Transition altitudes differ by country, so a field that publishes none
	// gets feet rather than an assumed eighteen thousand.
	published := &contract.Airport{TransitionAltitudeFt: 18_000, TransitionLevelFt: 19_000}
	assert.False(t, published.FlightLevel(17_999))
	assert.True(t, published.FlightLevel(18_000), "the transition altitude itself is a level")
	assert.True(t, published.FlightLevel(34_000))

	silent := &contract.Airport{}
	assert.False(t, silent.FlightLevel(34_000))
	assert.False(t, silent.FlightLevel(0))
}
