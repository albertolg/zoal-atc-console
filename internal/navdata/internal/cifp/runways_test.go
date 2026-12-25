package cifp_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// Tuxtla's own runway rows, as MMTG.dat writes them.
const (
	tuxtla15 = "RWY:RW15 ,+0061,      ,01503, ,    , ,   ;N16341718,W093015605,0000;"
	tuxtla33 = "RWY:RW33 ,-0061,      ,01508, ,ITGZ,1,   ;N16330799,W093011170,0000;"
)

// runwayRow is Tuxtla's row with its end and its position replaced. The places
// are made up.
func runwayRow(end, position string) string {
	return "RWY:" + end + ",     ,      ,01503, ,    , ,   ;" + position + ",0000;"
}

func runwayNames(rows ...string) []string {
	var names []string
	for _, runway := range cifp.Runways(strings.Join(rows, "\r\n")) {
		names = append(names, runway.Name())
	}
	return names
}

func TestARunwayIsItsTwoPublishedThresholds(t *testing.T) {
	runways := cifp.Runways(ottawaProcedures + tuxtla15 + "\n" + tuxtla33 + "\n")
	require.Len(t, runways, 1, "Ottawa's 07 is published here without its 25")
	require.Len(t, runways[0].Ends, 2)

	first, second := runways[0].Ends[0], runways[0].Ends[1]
	assert.Equal(t, "15", first.Ident)
	assert.InDelta(t, 16+34.0/60+17.18/3600, first.LatitudeDeg, 1e-9)
	assert.InDelta(t, -(93 + 1.0/60 + 56.05/3600), first.LongitudeDeg, 1e-9, "west is negative")
	assert.Equal(t, "33", second.Ident)
	assert.InDelta(t, 16+33.0/60+7.99/3600, second.LatitudeDeg, 1e-9)
	assert.InDelta(t, -(93 + 1.0/60 + 11.70/3600), second.LongitudeDeg, 1e-9)
}

func TestSouthIsNegativeAndEastIsPositive(t *testing.T) {
	runways := cifp.Runways(runwayRow("RW09 ", "S33560000,E151100000") + "\n" +
		runwayRow("RW27 ", "S33560000,E151120000"))
	require.Len(t, runways, 1)
	assert.InDelta(t, -(33 + 56.0/60), runways[0].Ends[0].LatitudeDeg, 1e-9)
	assert.InDelta(t, 151+10.0/60, runways[0].Ends[0].LongitudeDeg, 1e-9)
}

// Pairing 15L with 33L would draw a runway diagonally across the field.
func TestEachEndIsPairedWithItsOwnReciprocal(t *testing.T) {
	const place = "N16341718,W093015605"
	assert.Equal(t, []string{"15L/33R", "15C/33C", "15R/33L", "18/36", "01/19"}, runwayNames(
		runwayRow("RW15L", place), runwayRow("RW15C", place), runwayRow("RW15R", place),
		runwayRow("RW33L", place), runwayRow("RW33C", place), runwayRow("RW33R", place),
		runwayRow("RW18 ", place), runwayRow("RW36 ", place),
		runwayRow("RW01 ", place), runwayRow("RW19 ", place),
	))
}

func TestAnEndListedTwiceKeepsItsFirstPosition(t *testing.T) {
	runways := cifp.Runways(tuxtla15 + "\n" + runwayRow("RW15 ", "N10000000,W093015605") + "\n" + tuxtla33)
	require.Len(t, runways, 1)
	assert.InDelta(t, 16.571439, runways[0].Ends[0].LatitudeDeg, 1e-5)
}

// A threshold whose place cannot be read is no threshold, rather than one at
// zero north, zero east.
func TestAnEndWithNoReadablePositionMakesNoRunway(t *testing.T) {
	require.Equal(t, []string{"15/33"}, runwayNames(tuxtla15, tuxtla33))
	for name, row := range map[string]string{
		"no position":             "RWY:RW15 ,+0061,      ,01503, ,    , ,   ;",
		"no longitude":            "RWY:RW15 ,+0061,      ,01503, ,    , ,   ;N16341718;",
		"blank":                   runwayRow("RW15 ", "         ,          "),
		"a digit short":           runwayRow("RW15 ", "N1634171,W093015605"),
		"a letter among digits":   runwayRow("RW15 ", "N1634X718,W093015605"),
		"a sign for a digit":      runwayRow("RW15 ", "N-6341718,W093015605"),
		"no such hemisphere":      runwayRow("RW15 ", "X16341718,W093015605"),
		"beyond the antimeridian": runwayRow("RW15 ", "N16341718,W193015605"),
		"no runway end":           runwayRow("H1   ", "N16341718,W093015605"),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, runwayNames(row, tuxtla33))
		})
	}
}

func TestOnlyARunwayThatCouldExistIsReadAsOne(t *testing.T) {
	for value, want := range map[string][]string{
		"RW01": {"01"}, "RW36C": {"36C"}, " rw15b ": {"15L", "15R"},
		"RW00": nil, "RW37": nil, "RW37B": nil, "RW9": nil, "RWXX": nil, "RW": nil,
		"MIGLO": nil, "": nil,
	} {
		assert.Equal(t, want, cifp.RunwayEnds(value), "%q", value)
	}
}

// An end is a threshold with its elevation, whether or not the other end is
// published, and a blank elevation is sea level.
func TestThresholds(t *testing.T) {
	got := cifp.Thresholds("RWY:RW33 ,-0061,      ,01508, ,ITGZ,1,   ;N16330799,W093011170,0000;\r\n" +
		"RWY:RW09L,     ,      ,     , ,    , ,   ;N45000000,E010300000,0000;\nRWY:RW27,,,00001;nowhere;\n")
	if len(got) != 2 || got[0].Ident != "33" || got[0].ElevationFt != 1508 ||
		got[1] != (cifp.Threshold{Ident: "09L", LatitudeDeg: 45, LongitudeDeg: 10.5}) {
		t.Fatalf("read %+v", got)
	}
}
