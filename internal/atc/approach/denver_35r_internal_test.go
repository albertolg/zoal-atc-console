package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The way into 35R at Denver as it is published: the end of the CLASH5 arrival, the
// ILS from there, and its fixes.
var denver35RFixes = map[string]geo.Point{
	"ROCCS": geo.At(39.423155556, -104.518402778), "PURRL": geo.At(39.462344444, -104.588052778), "DOVVE": geo.At(39.492644444, -104.630438889),
	"DORRY": geo.At(39.533113889, -104.645350000), "DEANE": geo.At(39.587158333, -104.644694444),
	"DRUMM": geo.At(39.634341667, -104.644125000), "FRONZ": geo.At(39.749547222, -104.642716667),
}

func denver35R(latitude, longitude, altitudeFt, track, knots float64) *flownOn {
	a := denverArrival("35R", latitude, longitude, altitudeFt, track, knots)
	arrival := contract.Procedure{Kind: contract.ProcedureSTAR, Ident: "CLASH5", Runways: []string{"35R"}, Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: "ROCCS", Path: "IF"}, {Fix: "PURRL", Path: "TF", AltitudeFt: 9000, AltitudeRule: "@"}}}}}
	ils := denverILS("I35R", "35R", "DRUMM", "FRONZ", 353)
	ils.Segments[0].Legs[1].Role = contract.FixFinalApproach
	ils.Transitions = []string{"PURRL"}
	above := func(fix, path string) contract.ProcedureLeg {
		return contract.ProcedureLeg{Fix: fix, Path: path, AltitudeFt: 9000, AltitudeRule: "+"}
	}
	ils.Segments = append([]contract.ProcedureSegment{{Kind: contract.SegmentEnroute, Transition: "PURRL", Legs: []contract.ProcedureLeg{
		{Fix: "PURRL", Path: "IF", AltitudeFt: 9000, AltitudeRule: "@", Role: contract.FixInitialApproach},
		above("DOVVE", "TF"), above("DORRY", "TF"), above("DEANE", "TF"), above("DRUMM", "CF"),
	}}}, ils.Segments...)
	a.m.surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "KDEN", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "35R", LatitudeDeg: 39.832019, LongitudeDeg: -104.641726}, {Ident: "17L", LatitudeDeg: 39.864951, LongitudeDeg: -104.641315}}}}}, true, nil
	})
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KDEN", Country: "United States", LatitudeDeg: 39.8617, LongitudeDeg: -104.6732, ElevationFt: 5434,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: -8, MagneticVariationKnown: true,
			Procedures: []contract.Procedure{ils, arrival}}, true, nil
	})
	a.m.fixes = contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at, found := denver35RFixes[ident]
		return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, found, nil
	})
	a.input.Flight.Callsign = "UAL1047"
	return a
}
