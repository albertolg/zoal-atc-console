package navdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// OceanicVersion changes when the table below changes. It is part of the
// dataset identity because this data is not in any file the console hashes.
const OceanicVersion = "oceanic-v2"

// oceanicFacilities is the table of oceanic control areas. X-Plane has no
// apt.dat rows or atc.dat records for them, because there is no airport and no
// radar. There are only a handful in the world and they change rarely, so they
// are written down here.
//
// The frequencies are the datalink and voice channels these areas publish. A
// controller that cannot place an aircraft in one of these areas works no
// oceanic position at all rather than guessing.
func oceanicFacilities() []Facility {
	return []Facility{
		oceanic("Gander Oceanic", "CZQX", "CAN", 60, -50, 30, 45, -30, 8831000, 8891000),
		oceanic("Shanwick Oceanic", "EGGX", "GBR", 61, -30, 45, 61, -10, 8879000, 8942000),
		oceanic("Santa Maria Oceanic", "LPPO", "PRT", 45, -40, 20, 45, -15, 8906000, 6628000),
		oceanic("New York Oceanic", "KZWY", "USA", 44, -60, 20, 40, -40, 8846000, 6577000),
		oceanic("Reykjavik Oceanic", "BIRD", "ISL", 90, -75, 61, 73, 0, 8891000, 5616000),
		oceanic("Bodo Oceanic", "ENOB", "NOR", 90, -10, 65, 82, 30, 8891000, 5616000),
		oceanic("Anchorage Oceanic", "PAZA", "USA", 70, -180, 45, 60, -140, 8915000, 6655000),
		oceanic("Auckland Oceanic", "NZZO", "NZL", -5, 155, -60, -30, -175, 8867000, 5643000),
	}
}

// oceanic builds one area as a rectangle of airspace from the surface up. The
// real boundaries are more intricate, but a rectangle is enough to say which
// oceanic controller an aircraft over open water is talking to. Where the
// Navigraph export is installed, applyRegions replaces it with the published
// outline.
//
// The country is the state that provides the service, which decides whose order
// the controller works to: Shanwick is the UK's, New York the FAA's.
func oceanic(name, id, country string, northLat, westLon, southLat, midLat, eastLon float64, frequencies ...contract.FrequencyHz) Facility {
	_ = midLat
	return Facility{
		Name: name, FacilityID: id, ICAO: id, Country: country,
		Role: contract.RoleOceanic, Published: "oceanic",
		Frequencies: frequencies,
		Airspace: []Volume{{
			FloorFt: 0, CeilingFt: 60000,
			Points: []Point{
				{LatitudeDeg: northLat, LongitudeDeg: westLon},
				{LatitudeDeg: northLat, LongitudeDeg: eastLon},
				{LatitudeDeg: southLat, LongitudeDeg: eastLon},
				{LatitudeDeg: southLat, LongitudeDeg: westLon},
			},
		}},
	}
}

// oceanicFingerprint identifies the embedded table so a change to it produces a
// different dataset, exactly as a changed source file does.
func oceanicFingerprint() Fingerprint {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%s\n", OceanicVersion)
	for _, facility := range oceanicFacilities() {
		_, _ = fmt.Fprintf(digest, "%s|%s|%s|%v\n", facility.FacilityID, facility.Name, facility.Country, facility.Frequencies)
	}
	return Fingerprint{
		Kind: KindOceanic, Origin: OriginBuiltIn, Label: OceanicVersion,
		Path: "(built in)", SHA256: hex.EncodeToString(digest.Sum(nil)),
	}
}
