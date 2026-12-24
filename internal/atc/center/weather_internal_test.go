package center

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// said is a piece of phraseology the way an English-speaking pilot hears it,
// and nothing where it says nothing.
func said(words contract.Words) string {
	if words == nil {
		return ""
	}
	return words.In(contract.LanguageEnglish)
}

// Visibility is said in the unit the field's own report used: statute miles
// under the FAA and metres or kilometres under ICAO. A centre reading out
// "fifteen miles" at a field that reports "9999" has said a number nobody
// published there.
func TestVisibilityIsSaidInTheUnitsTheFieldReports(t *testing.T) {
	for meters, want := range map[int]string{
		// Ten kilometres or more is the "9999" group, whatever the report
		// filled in for it.
		10000: "one zero kilometres or more",
		20000: "one zero kilometres or more",
		24140: "one zero kilometres or more",
		// Kilometres between five and ten, metres rounded down to the
		// hundred below it.
		8000: "eight kilometres",
		5000: "five kilometres",
		4999: "five zero zero zero metres",
		1000: "one zero zero zero metres",
		800:  "eight zero zero metres",
		// A hundred metres is the least a report says, even where the report
		// said nothing at all (weatherWords does not ask with zero).
		50: "one zero zero metres",
		10: "one zero zero metres",
		0:  "one zero zero metres",
	} {
		assert.Equal(t, want, said(visibilityWords(meters, contract.StandardICAO)), "%d metres, ICAO", meters)
	}
	for meters, want := range map[int]string{
		// One thousand six hundred ten metres is a mile; a metre short of it
		// is less than one mile.
		24140: "one five miles",
		1610:  "one miles",
		1609:  "less than one mile",
		1000:  "less than one mile",
		500:   "less than one mile",
	} {
		assert.Equal(t, want, said(visibilityWords(meters, contract.StandardFAA)), "%d metres, FAA", meters)
	}
}

// The wind is said the way the field's own region says it: "two five zero at
// one zero" over North America, "two five zero degrees one zero knots" under
// ICAO. A gust is only a gust when it is above the sustained speed.
func TestTheWindIsSaidUnderTheStandardOfTheField(t *testing.T) {
	calm := contract.Wind{Calm: true}
	assert.Equal(t, "wind calm", said(windWords(calm, contract.StandardFAA)))
	assert.Equal(t, "wind calm", said(windWords(calm, contract.StandardICAO)), "calm has no speed to attach knots to")

	assert.Empty(t, said(windWords(contract.Wind{}, contract.StandardFAA)), "a report with no wind says nothing")
	assert.Empty(t, said(windWords(contract.Wind{DirectionDeg: 250}, contract.StandardICAO)), "nor a direction with no speed")

	variable := contract.Wind{SpeedKts: 8, Variable: true}
	assert.Equal(t, "wind variable at eight", said(windWords(variable, contract.StandardFAA)))
	assert.Equal(t, "wind variable at eight knots", said(windWords(variable, contract.StandardICAO)))

	steady := contract.Wind{DirectionDeg: 250, SpeedKts: 10}
	assert.Equal(t, "wind two five zero at one zero", said(windWords(steady, contract.StandardFAA)))
	assert.Equal(t, "wind two five zero degrees one zero knots", said(windWords(steady, contract.StandardICAO)))

	gusting := contract.Wind{DirectionDeg: 250, SpeedKts: 10, GustKts: 15}
	assert.Equal(t, "wind two five zero at one zero gusting one five", said(windWords(gusting, contract.StandardFAA)))
	assert.Equal(t, "wind two five zero degrees one zero knots gusting one five knots",
		said(windWords(gusting, contract.StandardICAO)))

	assert.Equal(t, "wind two five zero at one zero", said(windWords(contract.Wind{DirectionDeg: 250, SpeedKts: 10, GustKts: 10}, contract.StandardFAA)),
		"a gust equal to the sustained speed is not a gust")
	assert.Equal(t, "wind zero zero five at one zero", said(windWords(contract.Wind{DirectionDeg: 5, SpeedKts: 10}, contract.StandardFAA)),
		"a direction is always three digits")
}

// A cloud base is said in thousands and hundreds, and a base under a thousand
// is "one hundred" rather than a bare digit, because that is how the height is
// read off the display.
func TestACloudBaseIsSaidInThousandsAndHundreds(t *testing.T) {
	for feet, want := range map[int]string{
		0:    "one hundred",
		50:   "one hundred",
		900:  "niner hundred",
		2500: "two thousand five hundred",
		4000: "four thousand",
		9000: "niner thousand",
		500:  "five hundred",
	} {
		assert.Equal(t, want, said(heightWords(feet)), "%d feet", feet)
	}
}

// A subzero temperature is "minus", never a pause the pilot reads as the
// digit itself: five below is not "five".
func TestATemperatureBelowZeroIsSaidAsMinus(t *testing.T) {
	assert.Equal(t, "minus one", said(signedWords(-1)))
	assert.Equal(t, "minus one two", said(signedWords(-12)))
	assert.Equal(t, "five", said(signedWords(5)))
	assert.Equal(t, "zero", said(signedWords(0)))
}

// The sky is said lowest first and stops at the ceiling, and an obscured sky
// replaces the layers rather than adding to them.
func TestTheSkyIsSaidUpToTheFirstCeiling(t *testing.T) {
	assert.Equal(t, []string{"vertical visibility two hundred"},
		spokenLayers(skyWords(contract.Observation{VerticalVisibilityFt: 200})),
		"an obscured sky says the vertical visibility and nothing else")

	layers := []string{"few two thousand five hundred", "broken four thousand"}
	assert.Equal(t, layers, spokenLayers(skyWords(contract.Observation{Clouds: []contract.CloudLayer{
		{Cover: "FEW", BaseFtAGL: 2500}, {Cover: "BKN", BaseFtAGL: 4000}, {Cover: "OVC", BaseFtAGL: 9000},
	}})), "the sky stops at the ceiling")

	assert.Equal(t, []string{"scattered three thousand"},
		spokenLayers(skyWords(contract.Observation{Clouds: []contract.CloudLayer{{Cover: "SCT", BaseFtAGL: 3000}}})),
		"no ceiling means the whole sky is said")

	assert.Empty(t, spokenLayers(skyWords(contract.Observation{Clouds: []contract.CloudLayer{
		{Cover: "NSC", BaseFtAGL: 5000},
		{Cover: "FEW", BaseFtAGL: 0},
	}})), "a layer with no cover word or no base says nothing")
}

func spokenLayers(words []contract.Words) []string {
	out := make([]string, 0, len(words))
	for _, word := range words {
		out = append(out, said(word))
	}
	return out
}

// The altimeter is said in the convention the field published in. A field
// reporting Q1013 gives a QNH; one reporting A2992 gives an altimeter setting;
// reading the converted number instead has a pilot setting a pressure nobody
// published there.
func TestTheAltimeterIsSaidInWhatTheFieldPublished(t *testing.T) {
	// Both values are converted and carried, and the unit says which one the
	// station published. The other is never read out.
	assert.Equal(t, "QNH one zero one three",
		said(pressureWords(contract.Observation{AltimeterHPa: 1013, AltimeterInHg: 29.92, AltimeterUnit: contract.PressureHPa})))
	assert.Equal(t, "altimeter two niner niner two",
		said(pressureWords(contract.Observation{AltimeterHPa: 1013, AltimeterInHg: 29.92, AltimeterUnit: contract.PressureInHg})))

	// A unit with nothing published in it says nothing rather than falling
	// back to the other number, which is the one the station did not report.
	assert.Empty(t, said(pressureWords(contract.Observation{AltimeterInHg: 29.92, AltimeterUnit: contract.PressureHPa})),
		"a hectopascal report with no QNH does not fall back to the inches")
	assert.Empty(t, said(pressureWords(contract.Observation{AltimeterHPa: 1013})),
		"an unlabelled report with no inches says nothing")
	assert.Empty(t, said(pressureWords(contract.Observation{})), "a report with no setting says nothing")

	// The setting is four digits, so a hundredth of an inch is a zero.
	assert.Equal(t, "altimeter two niner niner zero",
		said(pressureWords(contract.Observation{AltimeterInHg: 29.9, AltimeterUnit: contract.PressureInHg})))
}

// The whole report, and the sheet the model reads: neither says anything where
// there is nothing to say, and CAVOK replaces the visibility and the sky.
func TestTheObservationIsSaidWholeAndIsNilWhenThereIsNothing(t *testing.T) {
	assert.Nil(t, weatherWords("CYOW", contract.Observation{}, contract.StandardFAA),
		"a bare field says nothing rather than a report")

	observed := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	assert.Equal(t, "CYOW weather at one one zero zero zulu, CAVOK, temperature five",
		said(weatherWords("CYOW", contract.Observation{ObservedAt: observed, CAVOK: true,
			VisibilityMeters: 20000, Clouds: []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 4000}},
			TemperatureC: new(5)}, contract.StandardFAA)),
		"CAVOK says nothing about the visibility or the cloud, and the rest is still said")

	assert.Equal(t, "CYOW weather, wind calm, visibility one five miles, broken four thousand",
		said(weatherWords("CYOW", contract.Observation{Wind: contract.Wind{Calm: true},
			VisibilityMeters: 24140, Clouds: []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 4000}}}, contract.StandardFAA)),
		"no observation time means the report is said without one")
}

// The detail is what the model chooses from and is never spoken, so it carries
// the raw report whole and the time in zulu.
func TestTheSheetTheModelReadsCarriesTheRawReport(t *testing.T) {
	observed := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	assert.Equal(t, "at CYOW, observed 1100Z: CYOW 011100Z 25010KT 15SM FEW025 05/M01 A2992",
		weatherDetail("CYOW", contract.Observation{ObservedAt: observed, Raw: "  CYOW 011100Z 25010KT 15SM FEW025 05/M01 A2992  "}),
		"the raw report is trimmed, not restated")
	assert.Equal(t, "at CYOW", weatherDetail("CYOW", contract.Observation{}),
		"nothing observed at a known time, and no raw group")
	assert.Equal(t, "at CYOW: METAR CYOW 110000Z", weatherDetail("CYOW", contract.Observation{Raw: "METAR CYOW 110000Z"}),
		"a raw group with no time is still the report")
}
