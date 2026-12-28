package navdata

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// locateLegEnds gives every leg that ends at a distance or on a radial what its
// procedure file left out: the position of the navaid, which CIFP does not write,
// and for a radial the variation the station is aligned to, which can be degrees
// away from the field's. A leg whose navaid is in no file is left with no
// position. It returns how many legs it located, and how many it could not.
func locateLegEnds(airports map[string]*Airport, navaids []Navaid) (located, missing int) {
	named := map[string][]Navaid{}
	for _, navaid := range navaids {
		named[navaid.Ident] = append(named[navaid.Ident], navaid)
	}
	for _, airport := range airports {
		for i := range airport.Procedures {
			for _, segment := range airport.Procedures[i].Segments {
				for j := range segment.Legs {
					end := &segment.Legs[j].End
					switch {
					case end.Navaid == "":
					case locateLegEnd(end, named[end.Navaid], geo.At(airport.LatitudeDeg, airport.LongitudeDeg)):
						located++
					default:
						missing++
					}
				}
			}
		}
	}
	return located, missing
}

// locateLegEnd places one leg's end by the navaids of its ident, nearest the
// position the file gives it or else the field. A distance is measured from a DME
// where one of them is, and a radial only from a VOR.
func locateLegEnd(end *contract.LegEnd, candidates []Navaid, field geo.Point) bool {
	at := geo.At(end.LatitudeDeg, end.LongitudeDeg)
	placed := at.Usable()
	if placed && end.RadialDeg == 0 {
		return true
	}
	if !placed {
		at = field
	}
	best, bestNM, bestDME, found := Navaid{}, 0.0, false, false
	for _, navaid := range candidates {
		if end.Region != "" && navaid.Region != end.Region || end.RadialDeg > 0 && navaid.Kind != NavaidVOR {
			continue
		}
		dme := navaid.Kind == NavaidDME || navaid.Kind == NavaidDMEStandalone
		away := roughRangeNM(at.LatitudeDeg, at.LongitudeDeg, navaid.LatitudeDeg, navaid.LongitudeDeg)
		if !found || dme && !bestDME || dme == bestDME && away < bestNM {
			best, bestNM, bestDME, found = navaid, away, dme, true
		}
	}
	if !found {
		end.LatitudeDeg, end.LongitudeDeg = 0, 0
		return false
	}
	end.LatitudeDeg, end.LongitudeDeg = best.LatitudeDeg, best.LongitudeDeg
	if end.RadialDeg > 0 {
		end.VariationDeg = best.BearingOrVar
	}
	return true
}
