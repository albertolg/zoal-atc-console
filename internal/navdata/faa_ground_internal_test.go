package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func groundOf(airport *Airport) []contract.FrequencyHz {
	var out []contract.FrequencyHz
	for _, frequency := range airport.Frequencies {
		if frequency.Service == ServiceGround {
			out = append(out, frequency.Hz)
		}
	}
	return out
}

func shipped(frequencies ...Frequency) *Airport {
	return &Airport{ICAO: "KDEN", Origin: OriginGlobal, Frequencies: frequencies}
}

// Denver as the simulator ships it has Ground on 121.85 and 127.5; the FAA lists
// 121.85 and 121.35 (#1848).
func TestAStaleGroundFrequencyIsReplaced(t *testing.T) {
	airport := shipped(
		Frequency{Service: ServiceDelivery, Hz: 118_750_000, Name: "CLNC DEL"},
		Frequency{Service: ServiceGround, Hz: 121_850_000, Name: "GND", Spoken: "Denver Ground", Code: "1053"},
		Frequency{Service: ServiceGround, Hz: 127_500_000, Name: "GND", Code: "1053"},
		Frequency{Service: ServiceTower, Hz: 124_300_000, Name: "TWR"},
	)
	changed := correctGround(airport, []publishedGround{{hz: 121_350_000}, {hz: 121_850_000}})

	assert.True(t, changed)
	assert.Equal(t, []contract.FrequencyHz{121_850_000, 121_350_000}, groundOf(airport), "the one it had stays first")
	assert.Equal(t, "Denver Ground", airport.Frequencies[1].Spoken, "and keeps its entry")
	assert.Equal(t, "GND", airport.Frequencies[2].Name, "the new one goes by the field's own label")
	assert.Equal(t, "faa:GND", airport.Frequencies[2].Code)
	assert.Equal(t, ServiceTower, airport.Frequencies[3].Service, "the other services stay where they were")
	assert.Len(t, airport.Frequencies, 4)
}

// A field's order is kept: the first published position is the one that is
// always open, and Atlanta's is Ground North and not the one for 10/28.
func TestTheFieldsOwnOrderIsKept(t *testing.T) {
	airport := shipped(
		Frequency{Service: ServiceGround, Hz: 121_900_000}, Frequency{Service: ServiceGround, Hz: 121_750_000},
		Frequency{Service: ServiceGround, Hz: 121_650_000},
	)
	changed := correctGround(airport, []publishedGround{{hz: 121_650_000}, {hz: 121_750_000}, {hz: 121_900_000}})

	assert.False(t, changed)
	assert.Equal(t, []contract.FrequencyHz{121_900_000, 121_750_000, 121_650_000}, groundOf(airport))
}

// Kennedy ships its spare first. The primary is the position that is open.
func TestASecondaryComesAfterThePrimary(t *testing.T) {
	airport := shipped(Frequency{Service: ServiceGround, Hz: 121_650_000}, Frequency{Service: ServiceGround, Hz: 121_900_000})
	changed := correctGround(airport, []publishedGround{{hz: 121_650_000, secondary: true}, {hz: 121_900_000}})

	assert.True(t, changed)
	assert.Equal(t, []contract.FrequencyHz{121_900_000, 121_650_000}, groundOf(airport))
}

// A frequency the field publishes for another service is not made Ground, and
// a field the FAA lists nothing for is left as it is.
func TestWhatIsNotCorrected(t *testing.T) {
	airport := shipped(
		Frequency{Service: ServiceGround, Hz: 121_900_000}, Frequency{Service: ServiceTower, Hz: 118_300_000},
	)
	assert.False(t, correctGround(airport, []publishedGround{{hz: 121_900_000}, {hz: 118_300_000}}))
	assert.Equal(t, []contract.FrequencyHz{121_900_000}, groundOf(airport))
	assert.False(t, correctGround(airport, nil))
}

// Scenery an operator installed is left as its author wrote it.
func TestInstalledSceneryIsNotCorrected(t *testing.T) {
	airport := shipped(Frequency{Service: ServiceGround, Hz: 127_500_000})
	airport.Origin = OriginCustom
	assert.Zero(t, CorrectGround(map[string]*Airport{"KDEN": airport}))
	assert.Equal(t, []contract.FrequencyHz{127_500_000}, groundOf(airport))

	airport.Origin = OriginGlobal
	assert.Equal(t, 1, CorrectGround(map[string]*Airport{"KDEN": airport}))
	assert.Contains(t, groundOf(airport), contract.FrequencyHz(121_350_000), "the table that ships lists Denver's")
}

func TestTheGroundTableReads(t *testing.T) {
	table := parseGroundTable("# a comment\nKJFK\t121900\tP\nKJFK\t121650\tS\nbroken line\nKXXX\tabc\tP\n")
	assert.Equal(t, map[string][]publishedGround{
		"KJFK": {{hz: 121_900_000}, {hz: 121_650_000, secondary: true}},
	}, table)
	assert.Greater(t, len(faaGround), 500)
}
