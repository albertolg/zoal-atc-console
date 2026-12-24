package terrain

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// rule is how far from the ground, and how high over it, one state has a radar
// position keep an aircraft.
type rule struct {
	// distanceNM is the distance anywhere, and nearNM the smaller one a state
	// allows less than rangeNM from the antenna. No range is no such allowance.
	distanceNM, nearNM, rangeNM float64
	// heightFt is added to the highest ground within the distance, and
	// mountainousFt where that ground is mountainous. A state with one figure
	// has it in both.
	heightFt, mountainousFt float64
	// allMountainous is all of the ground at mountainousFt
	// (contract.TerrainQuery).
	allMountainous bool
}

// twoHeights is a state that keeps aircraft higher over mountainous ground.
func (r *rule) twoHeights() bool { return r.mountainousFt > r.heightFt }

// rules is each state's published figures, by the code its airports publish.
// A state is added by adding its row.
var rules = map[string]rule{
	// Distances FAA JO 7210.3EE 3-8-1: 3 miles less than 40 from the antenna,
	// 5 at 40 and beyond or with several radars. Heights Order 8260.3G (TERPS)
	// 11-3-3: 1,000 feet, 2,000 in the designated mountainous areas of 14 CFR
	// 95 subpart B.
	"USA": {distanceNM: 5, nearNM: 3, rangeNM: 40, heightFt: 1000, mountainousFt: 2000},

	// TP 308 / GPH 209 Annex B (the 2011 edition was read; 9.1 is current):
	// 3 miles within 60 of the antenna, 5 beyond or with several radars; 1,000
	// feet, and "1500 feet or 2000 feet, as appropriate" in the designated
	// mountainous areas. Areas 2, 3 and 4, in the east, are the ones allowed
	// 1,500. Their outlines are in the Designated Airspace Handbook and in no
	// file here, so it is 2,000 in all of them.
	"CAN": {distanceNM: 5, nearNM: 3, rangeNM: 60, heightFt: 1000, mountainousFt: 2000},

	// CAP 493 12th edition, section 1 chapter 6, 14A, and CAP 777: 1,000 feet
	// within 5 miles, and no other figure for mountains. Its 3 miles are for
	// within 15 of the antenna with a surveillance minimum altitude chart
	// published, and there is no chart here.
	"GBR": {distanceNM: 5, heightFt: 1000, mountainousFt: 1000},

	// MOS Part 172 10.2.9.1: 1,000 feet within 5 miles, and no other figure for
	// mountains. Its 3 miles depend on the range the display is set to, which
	// nothing here knows.
	"AUS": {distanceNM: 5, heightFt: 1000, mountainousFt: 1000},

	// AIP New Zealand ENR 1.6 5.12 (a copy of March 2019). The 3,000 feet it
	// asks for in volcanic zones is not applied: no file here says where they
	// are.
	"NZL": {distanceNM: 5, heightFt: 1000, mountainousFt: 2000},
}

// elsewhere is for a state whose figures nobody has looked up, and for a
// position whose state is not known. Doc 8168 volume II, part II section 2
// chapter 6, 6.2.3 asks for 300 metres within 3 or 5 miles and has no figure
// for mountains; the higher one is SERA.5015(b)'s 2,000 feet over high terrain
// (docs/architecture/terrain.md, Decisions).
var elsewhere = rule{distanceNM: 5, heightFt: 1000, mountainousFt: 2000}

// provider is the state whose row a standard's other territories work to.
var provider = map[contract.Standard]string{
	contract.StandardFAA: "USA",
	contract.StandardUK:  "GBR",
}

// ruleOf is the figures for a position's published country.
func ruleOf(country string) rule {
	code, provided := provider[contract.StandardOf(country)]
	if !provided {
		code = contract.CountryCode(country)
	}
	if published, listed := rules[code]; listed {
		return published
	}
	return elsewhere
}

// distance is how far round a point the ground counts, for a position working
// from this antenna. One with none sees through several at once.
func (r *rule) distance(at, radar geo.Point) float64 {
	if r.rangeNM > 0 && radar.Usable() && at.DistanceNM(radar) < r.rangeNM {
		return r.nearNM
	}
	return r.distanceNM
}

const (
	// Mountainous is a height that changes by more than 3,000 feet within 10
	// miles (ICAO Doc 8168, Definitions: "changes of terrain
	// elevation exceed 900 m (3 000 ft) within a distance of 18.5 km (10.0
	// NM)"). It stands in for the areas a state designates, which no file here
	// has.
	reliefFt = 3000
	reliefNM = 10
)
