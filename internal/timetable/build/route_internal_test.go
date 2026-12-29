package build

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Three flights recorded on 9 December 2026 at Denver, each where its track turned,
// and the fixes near them where the simulator has them.
//
// FFT3294 and SWA1697 left 34L, flew the first fixes of its branch and were turned on
// course. On the way they passed TWEDT and KAYGG, which are on the branches of 16
// and 17 alone. SKW4657 came up from Colorado Springs to 35L, past PURRL and
// RPIDS, which are on the branches of CLASH5 to 35R and to 16R, and none on its own.
func TestARouteIsReadOffTheBranchOfTheRunwayUsed(t *testing.T) {
	denver := &procedures{
		ends: []navdata.Threshold{
			{Ident: "34L", LatitudeDeg: 39.8522, LongitudeDeg: -104.6966},
			{Ident: "35L", LatitudeDeg: 39.8283, LongitudeDeg: -104.6605},
		},
		sids: []procedure{
			{name: "EEONS8", branches: []branch{
				{runways: []string{"16L", "16R"}, fixes: []string{"GISTT", "KIDNG", "KAYGG", "LUPTN", "EEONS"}},
				{runways: []string{"34L", "34R"}, fixes: []string{"NUGGS", "HIDEF", "SHOBO", "LUPTN", "EEONS"}},
			}},
			{name: "EMMYS8", branches: []branch{
				{runways: []string{"16L", "16R"}, fixes: []string{"GISTT", "KIDNG", "TWEDT", "GASSS", "EMMYS"}},
				{runways: []string{"34L", "34R"}, fixes: []string{"NUGGS", "HIDEF", "BRSTO", "GASSS", "EMMYS"}},
			}},
		},
		stars: []procedure{{name: "CLASH5", branches: []branch{
			{fixes: []string{"CLASH", "EVRLY"}},
			{runways: []string{"16R"}, fixes: []string{"EVRLY", "ROOTZ", "RPIDS"}},
			{runways: []string{"35L"}, fixes: []string{"EVRLY", "RECRD", "ROCCS", "EBBLR"}},
			{runways: []string{"35R"}, fixes: []string{"EVRLY", "RECRD", "ROCCS", "PURRL"}},
		}}},
	}
	c := &charts{fixes: grid{}, onAirways: grid{}, fields: map[string]*procedures{"KDEN": denver, "KXXX": {}}}
	for ident, at := range map[string][2]float64{
		"NUGGS": {39.9488, -104.6106}, "HIDEF": {39.9548, -104.4016}, "BRSTO": {39.9147, -104.2154},
		"SHOBO": {39.9722, -104.1532}, "TWEDT": {39.8420, -104.1468}, "KAYGG": {39.9102, -104.1458},
		"GISTT": {39.7660, -104.5836}, "KIDNG": {39.8105, -104.3943}, "GASSS": {39.8716, -103.9098},
		"LUPTN": {39.9973, -103.9227}, "EMMYS": {39.8838, -103.7348}, "EEONS": {40.0216, -103.7697},
		"CLASH": {39.2864, -103.6989}, "EVRLY": {39.4417, -103.9932}, "RECRD": {39.4319, -104.2728},
		"ROCCS": {39.4232, -104.5184}, "EBBLR": {39.4202, -104.6232}, "PURRL": {39.4623, -104.5881},
		"ROOTZ": {39.6939, -104.5500}, "RPIDS": {39.7429, -104.6468},
	} {
		c.fixes.add(&place{ident, geo.At(at[0], at[1])})
	}
	for ident, at := range map[string][2]float64{
		"LIMEX": {39.6963, -103.9318}, "TXC": {39.6983, -103.2149}, "ADANE": {38.9159, -104.3990},
	} {
		c.onAirways.add(&place{ident, geo.At(at[0], at[1])})
	}
	flew := func(from, to string, track ...[3]float64) flown {
		f := flown{origin: &field{icao: from}, destination: &field{icao: to}}
		for _, at := range track {
			f.samples = append(f.samples, sample{at: at[0], lat: at[1], lon: at[2]})
		}
		return f
	}
	for callsign, recorded := range map[string]struct {
		flown  flown
		runway string
		want   string
	}{
		"FFT3294": {flew("KDEN", "KXXX", [][3]float64{
			{0, 39.8562, -104.6965}, {51, 39.8913, -104.6933}, {100, 39.9267, -104.6553}, {113, 39.9344, -104.6400},
			{222, 39.9707, -104.4519}, {285, 39.9601, -104.3196}, {302, 39.9451, -104.2852}, {554, 39.6103, -103.8232},
			{568, 39.5924, -103.7921}, {883, 39.3495, -102.9412}}...), "34L", "EMMYS8 BRSTO DCT LIMEX"},
		"SWA1697": {flew("KDEN", "KXXX", [][3]float64{
			{0, 39.8565, -104.6965}, {49, 39.8893, -104.6933}, {97, 39.9248, -104.6528}, {115, 39.9368, -104.6317},
			{184, 39.9585, -104.5091}, {287, 39.9532, -104.2943}, {319, 39.9373, -104.2294}, {505, 39.7616, -103.8011},
			{522, 39.7491, -103.7592}, {544, 39.7392, -103.7034}, {884, 39.6588, -102.7275}}...), "34L", "EEONS8 HIDEF DCT TXC"},
		"SKW4657": {flew("KXXX", "KDEN", [][3]float64{
			{0, 38.7836, -104.6858}, {81, 38.8387, -104.6830}, {103, 38.8559, -104.6721}, {282, 38.9213, -104.3710},
			{302, 38.9397, -104.3435}, {319, 38.9603, -104.3325}, {330, 38.9746, -104.3314}, {415, 39.0762, -104.3563},
			{884, 39.5349, -104.6620}, {1268, 39.8440, -104.6604}}...), "35L", "ADANE"},
	} {
		t.Run(callsign, func(t *testing.T) {
			got := c.file(recorded.flown)
			used := got.departureRunway
			if used == "" {
				used = got.arrivalRunway
			}
			assert.Equal(t, recorded.runway, used)
			assert.Equal(t, recorded.want, got.route)
		})
	}
}
