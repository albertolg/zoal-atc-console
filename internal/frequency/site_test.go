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
	for _, other := range []string{"", "controller:CYOW_GND", "@1,2", "@a,b,c,d", "@NaN,1,0,", "@1,Inf,0,"} {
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

// A VHF radio reaches the horizon and no further, from the height its antenna
// is at. Miles are along a meridian, sixty to the degree.
func TestAChannelIsHeardAsFarAsTheRadioHorizon(t *testing.T) {
	const tower, hf = contract.FrequencyHz(118_800_000), contract.FrequencyHz(5_598_000)
	denver := geo.At(39.86, -104.67)
	north := func(nm float64) geo.Point { return geo.At(denver.LatitudeDeg+nm/60, denver.LongitudeDeg) }
	aircraft := func(at geo.Point, altitudeFt float64, onGround bool) frequency.Site {
		return frequency.SiteOf(contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			AltitudeFtMSL: altitudeFt, OnGround: onGround})
	}
	for name, test := range map[string]struct {
		from, to frequency.Site
		channel  contract.FrequencyHz
		want     bool
	}{
		"two on neighbouring ramps":                {aircraft(denver, 5400, true), aircraft(north(20), 5400, true), tower, true},
		"two on ramps forty miles apart":           {aircraft(denver, 5400, true), aircraft(north(40), 5400, true), tower, false},
		"the same two once they are flying":        {aircraft(denver, 5400, false), aircraft(north(40), 5400, false), tower, true},
		"a cruising airliner and a field":          {aircraft(denver, 35000, false), frequency.FieldSite(north(230)), tower, true},
		"the field and the airliner":               {frequency.FieldSite(north(230)), aircraft(denver, 35000, false), tower, true},
		"a field over the airliner's horizon":      {aircraft(denver, 35000, false), frequency.FieldSite(north(260)), tower, false},
		"two airliners":                            {aircraft(denver, 35000, false), aircraft(north(450), 35000, false), tower, true},
		"two airliners an ocean apart":             {aircraft(denver, 35000, false), aircraft(north(2000), 35000, false), tower, false},
		"the same two on HF":                       {aircraft(denver, 35000, false), aircraft(north(2000), 35000, false), hf, true},
		"below sea level is still a mast's height": {aircraft(denver, -200, false), aircraft(north(20), -200, false), tower, true},
		"a place not known is in range":            {frequency.Site{}, frequency.FieldSite(denver), tower, true},
		"and in range of whoever asks":             {frequency.FieldSite(denver), frequency.Site{}, tower, true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, test.from.Reaches(test.to, test.channel))
		})
	}
}
