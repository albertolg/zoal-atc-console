package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Below the published sector altitude, at a field in mountains (A96).

// mountains is a field in them: what the ground needs over each point as it is,
// and what it needs where all of it counts as mountainous, a thousand feet more
// over a plain.
type mountains struct {
	ground
	all ground
	// flat is a field with none round it after all.
	flat bool
	// within is the distance the field was looked at for mountains.
	within *float64
}

func (m *mountains) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	if query.WithinNM > 0 {
		if m.within != nil {
			*m.within = query.WithinNM
		}
		return contract.TerrainMinimum{AltitudeFt: 11000, Basis: contract.TerrainMesh, At: query.Path[0], Mountainous: !m.flat}, nil
	}
	if query.AllMountainous && m.all != nil {
		return m.all.Minimum(ctx, query)
	}
	return m.ground.Minimum(ctx, query)
}

// valley is mountains round a valley floor the approach is flown down: 9,000
// feet published over all of it, and far less needed over the floor.
func valley(feet int) *mountains {
	return &mountains{
		ground: level(feet-1000, contract.TerrainMesh),
		all:    level(feet, contract.TerrainMesh),
	}
}

// among is an arrival at a field whose sectors are published at so many feet.
func among(t *testing.T, sectorFt int, terrain contract.Terrain, world contract.WorldView, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R, {Kind: contract.ProcedureSTAR, Ident: "DEANS4"}}
	field.SafeAltitudes = sectorAltitude(sectorFt)
	return arrivalInto(t, field, "DEANS DEANS4", approachFixes(), terrain, world, turns...)
}

// The arrival comes down to what the ground allows, 2,000 feet over the valley
// and not the 1,000 a plain needs, and final is joined there: not at the sector
// altitude, over the glidepath.
func TestAnArrivalInMountainsGoesBelowTheSector(t *testing.T) {
	within := 0.0
	terrain := valley(3600)
	terrain.within = &within
	for _, start := range arrivals() {
		f := startingAt(start)
		h := among(t, 9000, terrain, start)
		f.flown(t, h, terrain.all)
		require.NotNil(t, approachState(t, h).Approach, f.words())
		assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
		said := f.words()
		assert.Contains(t, said[len(said)-1], "maintain three thousand six hundred until established on the localizer")
		for _, text := range said {
			assert.NotContains(t, text, "climb")
			assert.NotContains(t, text, "three-sixty")
		}

		before := startingAt(start)
		h = among(t, 9000, nil, start)
		before.flown(t, h, nil)
		assert.NotContains(t, strings.Join(before.words(), "\n"), "three thousand six hundred", "the sector holds it up without the ground")
	}
	assert.Equal(t, 25.0, within)
}

// The sector altitude stands wherever the ground does not say better: at a field
// with no mountains, where the mesh has no tile, where the port fails, and where
// the ground with the masts allowed for needs more than it.
func TestTheSectorStandsWithoutMountainsUnderIt(t *testing.T) {
	flat := valley(3600)
	flat.flat = true
	gridded := valley(3600)
	gridded.all = level(3600, contract.TerrainGrid)
	unknown := valley(3600)
	unknown.all = level(3600, contract.TerrainUnknown)
	failing := brokenTerrain{}
	start := arrivals()[0]
	without := startingAt(start)
	h := among(t, 5000, nil, start)
	without.flown(t, h, nil)
	require.NotNil(t, approachState(t, h).Approach)
	for name, terrain := range map[string]contract.Terrain{"flat": flat, "failing": &failing} {
		t.Run(name, func(t *testing.T) {
			with := startingAt(start)
			h := among(t, 5000, terrain, start)
			with.flown(t, h, nil)
			assert.Equal(t, without.heard, with.heard)
		})
	}
	for name, terrain := range map[string]contract.Terrain{
		"grid": gridded, "no tile": unknown, "higher": valley(5800),
	} {
		t.Run(name, func(t *testing.T) {
			with := startingAt(start)
			h := among(t, 5000, terrain, start)
			with.flown(t, h, level(5000, contract.TerrainMesh))
			require.NotNil(t, approachState(t, h).Approach, with.words())
			assert.GreaterOrEqual(t, with.lowest, 0.0, with.words())
			assert.Contains(t, with.words()[len(with.heard)-1], "maintain five thousand until established")
		})
	}
}

// An aircraft flying its arrival has the altitudes that publishes. Into Salzburg
// on NUBR3R it was brought down below them, "cancel level restrictions", and
// passed 370 feet over a mountain.
func TestAnArrivalAsPublishedKeepsTheSector(t *testing.T) {
	star, ils, fixes := joiningArrival()
	field := cyow
	field.Procedures = []contract.Procedure{ils, star}
	field.SafeAltitudes = sectorAltitude(6000)
	on := relativeTo(20, 6.5, 120, 9000)
	for name, terrain := range map[string]contract.Terrain{"without the ground": nil, "with it": valley(3600)} {
		t.Run(name, func(t *testing.T) {
			h := arrivalInto(t, field, "DCT ENTRY TEST1A", fixes, terrain, on, judgementStub{Intent: "approach_request", Confidence: 0.95,
				Slots: map[string]string{"approach": "ils", "runway": "08R"}})
			require.NotNil(t, approachState(t, h).Assigned)
			assert.Equal(t, 6000, approachState(t, h).Assigned.AltitudeFt)
			result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
			require.NoError(t, err)
			assert.Equal(t, "TEST123, maintain six thousand until JOINX, cleared ILS runway zero eight right approach.", result.Transmission.Text)
		})
	}
}

// Higher ground under the base than under the downwind: the downwind is flown at
// what the base needs. Into Kelowna an arrival brought down to 8,100 on one had
// to be climbed to 8,700 for the other.
func TestTheDownwindIsFlownAtWhatTheBaseNeeds(t *testing.T) {
	terrain := valley(3600)
	terrain.all = hill(4800, func(out, left float64) bool { return out > 10 && left > 0.2 && left < 3 })
	terrain.ground = terrain.all
	start := relativeTo(-24, 6, 279, 9000)
	f := startingAt(start)
	h := among(t, 9000, terrain, start)
	f.flown(t, h, terrain.all)
	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	for _, text := range f.words() {
		assert.NotContains(t, text, "climb")
	}
}

// What a level with a heading leaves out, the next heading finds. Each of these
// was sent down to what the first few minutes of its vector needed and was under
// the minimum two minutes later, at Eagle and at Innsbruck.
func TestALevelWithAHeadingIsForWhatComesAfterIt(t *testing.T) {
	for name, tc := range map[string]struct {
		start contract.WorldView
		high  func(out, left float64) bool
	}{
		// Still pointing at final when it is turned onto its downwind.
		"the base, pointing at final": {relativeTo(6, 11, 120, 9000),
			func(out, left float64) bool { return out > 8 && left > -1 && left < 5 }},
		// The base is turned further out than where it was first to be.
		"a base further out": {relativeTo(-10, 5, 279, 12000),
			func(out, left float64) bool { return out > 15 && left > -1 && left < 3 }},
		// A turn onto final that the ground does not let be given.
		"past the final course": {relativeTo(-24, 6, 279, 9000),
			func(out, left float64) bool { return out > 8 && left < -0.2 }},
	} {
		t.Run(name, func(t *testing.T) {
			terrain := valley(3600)
			terrain.all = hill(5600, tc.high)
			terrain.ground = terrain.all
			f := startingAt(tc.start)
			h := among(t, 9000, terrain, tc.start)
			f.flown(t, h, terrain.all)
			assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
		})
	}
}

// Over ground that falls away a step at a time the next is given as the last is
// reached, each is worth saying, and the last couple of hundred feet are not.
func TestStepsDownAreWorthSaying(t *testing.T) {
	terrain := mountains{ground: func(at geo.Point) (int, contract.TerrainBasis) {
		out, _ := onFinal08R(at)
		return 3200 + 300*int(max(0, -out)/2), contract.TerrainMesh
	}}
	start := relativeTo(-24, 6, 279, 12000)
	f := startingAt(start)
	h := among(t, 12000, &terrain, start)
	f.flown(t, h, terrain.ground)
	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	descents := 0
	for _, text := range f.words() {
		assert.NotContains(t, text, "climb")
		if strings.Contains(text, "descend") {
			descents++
		}
	}
	assert.LessOrEqual(t, descents, 5, f.words())
}

// An alert at a field in mountains climbs the aircraft to what the ground needs,
// and not to a sector altitude thousands of feet over the one it was given.
func TestAnAlertInMountainsClimbsToTheGroundsMinimum(t *testing.T) {
	ridge := &rising{feet: 2500}
	for name, tc := range map[string]struct {
		terrain contract.Terrain
		want    string
	}{
		"as published": {ridge.relief(), "safe altitude niner thousand"},
		"in mountains": {&inMountains{ridge.relief()}, "climb and maintain three thousand five hundred"},
	} {
		t.Run(name, func(t *testing.T) {
			ridge.up = false
			h := (&warned{country: "CAN Canada", terrain: tc.terrain, sectorFt: 9000}).asking(t, onTheDownwind)
			ridge.up = true
			text, _ := observed(t, h, sinkingAt(onTheDownwind, 3000, 1500))
			assert.Contains(t, text, tc.want)
		})
	}
}

// inMountains is relief at a field in mountains.
type inMountains struct{ relief }

func (r *inMountains) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	minimum, err := r.relief.Minimum(ctx, query)
	if err != nil {
		return contract.TerrainMinimum{}, err
	}
	minimum.Mountainous = query.WithinNM > 0
	return minimum, err
}
