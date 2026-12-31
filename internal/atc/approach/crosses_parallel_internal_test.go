package approach

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// UAL1450 was on its base for 35L at Denver at 11,000 feet, east of the final of 35R, where
// AAL2762 was cleared and joining at 10,000. It was cleared to 9,000 "until established", across
// that final and through that level, and passed 0.27 miles from it (kden/13, 18:13:19).
func ual1450(otherAlt float64, runway string) (*flownOn, final) {
	a := denver35R(39.440863, -104.570921, 11000, 250.5, 226.7)
	a.m.surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "KDEN", Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{{Ident: "35R", LatitudeDeg: 39.832019, LongitudeDeg: -104.641726}, {Ident: "17L", LatitudeDeg: 39.864951, LongitudeDeg: -104.641315}}},
			{Ends: []contract.RunwayEnd{{Ident: "35L", LatitudeDeg: 39.832019, LongitudeDeg: -104.6606}, {Ident: "17R", LatitudeDeg: 39.864951, LongitudeDeg: -104.6602}}},
		}}, true, nil
	})
	a.m.levels = recordedLevels{}
	a.told(Assignment{AltitudeFt: 11000, HeadingDeg: 262, HeadingTrueDeg: 270.4})
	a.flying("AAL2762", 39.411206, -104.635554, otherAlt, 197.8, 332.3, int(otherAlt))
	line := clearedLine("AAL2762", runway)
	line.At, line.Until = a.input.Since(), a.input.Since().Add(clearedStands)
	a.m.landing = &landingOrder{places: []contract.LandingPlace{line}}
	f, _ := a.m.finalFor(context.Background(), a.input, "35L", denverILS("I35L", "35L", "DRUMM", "FRONZ", 353))
	return a, f
}

func TestOneCrossingAParallelsFinalStaysOverTheOneClearedThere(t *testing.T) {
	until := func(otherAlt float64, runway string) int {
		a, f := ual1450(otherAlt, runway)
		return a.m.levelUntilJoined(t.Context(), a.state, a.input, f, 9000)
	}
	assert.Equal(t, 11000, until(10000, "35R"))
	assert.Equal(t, 10000, until(9000, "35R"), "the lowest that keeps a thousand feet")
	assert.Equal(t, 9000, until(7000, "35R"), "far enough below")
}

// From its own side of both finals it crosses nobody's.
func TestOneJoiningFromItsOwnSideCrossesNoParallel(t *testing.T) {
	a, f := ual1450(10000, "35R")
	a.input.World.Ownship.LongitudeDeg = -104.76
	parallel := f.shiftedTo(contract.RunwayEnd{Ident: "35R", LatitudeDeg: 39.832019, LongitudeDeg: -104.641726})
	assert.False(t, f.liesAcross(parallel, a.input.World.Ownship))
}
