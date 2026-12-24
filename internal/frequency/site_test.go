package frequency_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func TestASiteIsReadBackAsItWasWritten(t *testing.T) {
	for _, site := range []frequency.Site{
		{},
		{Station: "CZYZ_CTR"},
		{Point: geo.At(-33.9461, 151.1772), HeightFt: 35000, Station: "odd|name,with@marks"},
	} {
		written := site.String()
		assert.NotContains(t, written, "|", "a member is split on it")
		read, ok := frequency.ParseSite(written)
		assert.True(t, ok, written)
		assert.Equal(t, site, read)
	}
	for _, other := range []string{"", "controller:CYOW_GND", "@1,2", "@a,b,c,d"} {
		_, ok := frequency.ParseSite(other)
		assert.False(t, ok, other)
	}
}

// Two low aircraft at the ends of one centre do not hear each other, and the
// centre still has one voice.
func TestAStationReachesItselfHoweverFarApartItsAircraftAre(t *testing.T) {
	const centre = contract.FrequencyHz(132_450_000)
	west := frequency.Site{Point: geo.At(48, -89), HeightFt: 3000}
	east := frequency.Site{Point: geo.At(45, -75), HeightFt: 3000}
	assert.False(t, west.Reaches(east, centre))
	westOnToronto := west.For("CZYZ_CTR")
	assert.True(t, westOnToronto.Reaches(east.For("CZYZ_CTR"), centre))
	assert.False(t, westOnToronto.Reaches(east.For("CZUL_CTR"), centre))
}
