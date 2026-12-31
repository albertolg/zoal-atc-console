//go:build xplane

package approach_test

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// These tests fly whole arrivals by this position over the installation's own
// ground and with its own procedures, each twice: with the ground and without.
// The aircraft is motion's, which reads everything back and does it; there is
// no wind and no other traffic.

// published is a dataset kept in memory for the length of the test.
type published struct {
	mutex     sync.Mutex
	chunks    map[string][]byte
	manifests map[string]navdata.Manifest
	active    string
}

func (p *published) Lease(context.Context, string, string) (bool, error) { return true, nil }
func (p *published) Release(context.Context, string, string) error       { return nil }

func (p *published) PutChunk(_ context.Context, id string, ref navdata.ChunkRef, body []byte) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.chunks[id+"/"+string(ref.Kind)+"/"+ref.Key] = body
	return nil
}

func (p *published) Chunk(_ context.Context, id string, ref navdata.ChunkRef) ([]byte, bool, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	body, found := p.chunks[id+"/"+string(ref.Kind)+"/"+ref.Key]
	return body, found, nil
}

func (p *published) PutManifest(_ context.Context, manifest navdata.Manifest) error {
	p.manifests[manifest.DatasetID] = manifest
	return nil
}

func (p *published) Manifest(_ context.Context, id string) (navdata.Manifest, bool, error) {
	manifest, found := p.manifests[id]
	return manifest, found, nil
}

func (p *published) Activate(_ context.Context, id string) (string, error) {
	previous := p.active
	p.active = id
	return previous, nil
}

func (p *published) Active(context.Context) (string, bool, error) {
	return p.active, p.active != "", nil
}

// installed is the installation ZOAL_ATC_XPLANE names, ~/X-Plane 12 when it
// names none: what it publishes, and its ground.
type installed struct {
	dataset   *navdata.Dataset
	directory *routing.Directory
	ground    *terrain.Ground
}

func installation(t *testing.T) installed {
	t.Helper()
	root := os.Getenv("ZOAL_ATC_XPLANE")
	if root == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		root = filepath.Join(home, "X-Plane 12")
	}
	store := &published{chunks: map[string][]byte{}, manifests: map[string]navdata.Manifest{}}
	builder, err := navdata.NewBuilder(store, "approach-live-test", slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	_, err = builder.Ensure(t.Context(), root)
	require.NoError(t, err, "this suite reads a real X-Plane installation; point at one with ZOAL_ATC_XPLANE")
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)
	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{})
	require.NoError(t, err)
	ground, err := terrain.New(dataset, terrain.GroundConfig{Scenery: terrain.SceneryUnder(root), Cache: t.TempDir()}, nil)
	require.NoError(t, err)
	return installed{dataset: dataset, directory: directory, ground: ground}
}

// arrivalFlown is one arrival: where and how it starts, the plan it filed and
// the approach its pilot asks for, if any, some time after checking in.
type arrivalFlown struct {
	name, field, runway, aircraft string
	route                         string
	start                         motion.State
	legs                          []motion.Leg
	asks                          *judgementStub
	asksAfter                     time.Duration
	// sinksAfter is when the aircraft leaves its level for the ground, whatever
	// it was told; zero is never.
	sinksAfter time.Duration
	// clear is a day for a visual approach, at a runway with no other.
	clear bool
}

// spoken is one transmission and where the aircraft was.
type spoken struct {
	after      time.Duration
	text       string
	altitudeFt float64
	minima     string
}

type groundFlight struct {
	heard  []spoken
	alerts []spoken
	// The least height over the highest ground in the half-mile cell under
	// it: on this position's headings, and all the way to three miles out.
	vectored, least low
	// over is the least an aircraft was over its state's own minimum on this
	// position's headings, from when it first was at or above one.
	over low
	// joined is how far it was over a three-degree glidepath when it met the
	// final course, cleared.
	joined          low
	cleared, handed bool
	landed          bool
}

type low struct {
	feet   float64
	at     geo.Point
	after  time.Duration
	height float64
}

func (l *low) String() string {
	if math.IsInf(l.feet, 1) {
		return "never"
	}
	return fmt.Sprintf("%.0f ft at %v, %.0f ft, (%.3f, %.3f)", l.feet, l.after, l.height, l.at.LatitudeDeg, l.at.LongitudeDeg)
}

// measuring is the ground, and the highest minimum it gave since it was last
// asked what that was.
type measuring struct {
	contract.Terrain
	highest contract.TerrainMinimum
}

func (m *measuring) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	minimum, err := m.Terrain.Minimum(ctx, query)
	if minimum.Known() && minimum.AltitudeFt > m.highest.AltitudeFt {
		m.highest = minimum
	}
	return minimum, err
}

func (in *installed) fly(t *testing.T, a arrivalFlown, over contract.Terrain) groundFlight {
	t.Helper()
	ctx := t.Context()
	field, found, err := in.dataset.Airport(ctx, a.field)
	require.NoError(t, err)
	require.True(t, found, a.field)
	var measured *measuring
	if over != nil {
		measured = &measuring{Terrain: over}
		over = measured
	}
	model := &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}
	if a.asks != nil {
		model.turns = append(model.turns, *a.asks)
	}
	places := navdata.NewPlaces(in.dataset)
	runway, placed := places.Runway(a.field, a.runway)
	require.True(t, placed, a.runway)
	module := approach.New(approach.Dependencies{
		Model: model, Airports: navdata.ControllerAirports(in.dataset), Nearby: navdata.ControllerNearby(in.dataset),
		Surfaces: in.dataset, Fixes: navdata.ControllerFixes(in.dataset), Stations: in.directory, Sectors: in.directory,
		Airspace: in.directory, Jurisdictions: in.directory, Telephony: airline.Designators(),
		Sizes: aircraft.FAACharacteristics(), Terrain: over,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: a.runway}, true, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
			if a.clear {
				return contract.Observation{Station: station, ObservedAt: observedAt, VisibilityMeters: 10000,
					AltimeterInHg: 30.04, AltimeterHPa: 1017, AltimeterUnit: contract.PressureInHg}, true, nil
			}
			return contract.Observation{Station: station, ObservedAt: observedAt, VisibilityMeters: 3000,
				Clouds:        []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 700}},
				AltimeterInHg: 29.92, AltimeterHPa: 1013.25, AltimeterUnit: contract.PressureInHg}, true, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: a.field, Route: a.route, AircraftICAO: a.aircraft, ArrivalRunway: a.runway}, true, nil
		}),
	})
	h, err := scenario.New(module)
	require.NoError(t, err)
	station := contract.StationView{ID: a.field + "_APP", Facility: a.field, Name: strings.ToUpper(field.City) + " APPROACH",
		Role: contract.RoleApproach, FrequencyHz: approachChannel, Country: field.Country}
	positions, err := in.directory.At(ctx, a.field)
	require.NoError(t, err)
	for _, position := range positions {
		if position.Role == contract.RoleApproach {
			station = position
			break
		}
	}
	h.Station(station).Tune(station.FrequencyHz)
	h.Telephony(airline.Designators()).Flight(contract.FlightView{ID: "flight-1", Callsign: "ANZ115"})
	h.Tune(station.FrequencyHz)

	flying := motion.Airborne(a.start, motion.PerformanceOf(a.aircraft))
	flying.Toward(geo.At(field.LatitudeDeg, field.LongitudeDeg))
	if len(a.legs) > 0 {
		flying.DescendVia(a.legs)
	}
	world := func() contract.WorldView {
		s := flying.State
		return contract.WorldView{Ownship: contract.AircraftState{
			LatitudeDeg: s.Position.LatitudeDeg, LongitudeDeg: s.Position.LongitudeDeg, AltitudeFtMSL: s.AltitudeFt,
			PressureAltitudeFt: s.AltitudeFt, PressureAltitudeKnown: true, VerticalSpeedFpm: s.VerticalSpeedFPM,
			GroundspeedKts: s.GroundspeedKts, IndicatedAirspeedKts: s.GroundspeedKts, HeadingDeg: s.HeadingDeg,
			GroundTrackDeg: s.HeadingDeg, GroundTrackKnown: true, OnGround: s.OnGround, AircraftType: a.aircraft,
		}}
	}
	never := low{feet: math.Inf(1)}
	out := groundFlight{vectored: never, least: never, over: never, joined: never}
	var acting *contract.Transmission
	actAt := time.Duration(0)
	circling, circled, turned := 0.0, 0.0, 0.0
	hear := func(now time.Duration, said *contract.Transmission) {
		if said == nil {
			return
		}
		line := spoken{after: now, text: said.Text, altitudeFt: flying.State.AltitudeFt}
		if measured != nil {
			line.minima = fmt.Sprintf("%d ft (%v) at %.3f, %.3f", measured.highest.AltitudeFt, measured.highest.Basis,
				measured.highest.At.LatitudeDeg, measured.highest.At.LongitudeDeg)
			measured.highest = contract.TerrainMinimum{}
		}
		out.heard = append(out.heard, line)
		if said.Category == contract.CategorySafetyAlert {
			out.alerts = append(out.alerts, line)
		}
		acting, actAt = said, now+10*time.Second
	}
	first, err := h.World(world()).Pilot(ctx, "approach, with you")
	require.NoError(t, err)
	hear(0, first.Transmission)
	asked := a.asks == nil
	for now := time.Second; now < time.Hour && !flying.State.OnGround; now += time.Second {
		h.Advance(time.Second)
		if now == a.sinksAfter {
			flying.Altitude(0)
		}
		if circling != 0 {
			// The order carries no element for a three-sixty, so the pilot
			// flies it: round to the heading it was on, at three degrees a
			// second.
			turned += math.Abs(circling)
			flying.Heading(circled + turned*math.Copysign(1, circling))
			if turned >= 360 {
				circling, turned = 0, 0
			}
		}
		flying.Advance(1)
		if acting != nil && now >= actAt {
			said := acting
			acting = nil
			require.NoError(t, h.Played(ctx))
			if key, owed := h.ReadbackKey(ctx); owed {
				_, err := h.World(world()).Press(ctx, key)
				require.NoError(t, err)
			}
			flying.Obey(said.Elements, a.field, places)
			switch {
			case strings.Contains(said.Text, "right three-sixty"):
				circling, circled = 3, flying.State.HeadingDeg
			case strings.Contains(said.Text, "left three-sixty"):
				circling, circled = -3, flying.State.HeadingDeg
			}
			for _, element := range said.Elements {
				out.cleared = out.cleared || element.Kind == contract.ElementClearedApproach || element.Kind == contract.ElementClearedVisual
				if element.Kind == contract.ElementContact {
					out.handed = true
					flying.Obey([]contract.Element{{Kind: contract.ElementClearedLand, Runway: a.runway}}, a.field, places)
				}
			}
		}
		at, height := flying.State.Position, flying.State.AltitudeFt
		if miles := at.DistanceNM(runway.Threshold); out.cleared && math.IsInf(out.joined.feet, 1) && miles > 3 {
			off := math.Remainder(at.BearingTo(runway.Threshold)-runway.CourseDeg, 360)
			if math.Abs(miles*math.Sin(off*math.Pi/180)) < 0.3 && math.Abs(off) < 90 &&
				math.Abs(math.Remainder(flying.State.HeadingDeg-runway.CourseDeg, 360)) < 45 {
				out.joined = low{feet: height - field.ElevationFt - miles*318, at: at, after: now, height: height}
			}
		}
		if feet, known, err := in.ground.Ground(ctx, []geo.Point{at}); err == nil && known && at.DistanceNM(runway.Threshold) > 3 {
			here := low{feet: height - feet, at: at, after: now, height: height}
			if here.feet < out.least.feet {
				out.least = here
			}
			if state := approachState(t, h); state.Vectoring != nil {
				if here.feet < out.vectored.feet {
					out.vectored = here
				}
				minimum, err := in.ground.Minimum(ctx, contract.TerrainQuery{
					Path: []geo.Point{at}, Country: station.Country, Radar: geo.At(field.LatitudeDeg, field.LongitudeDeg),
				})
				require.NoError(t, err)
				here.feet = height - float64(minimum.AltitudeFt)
				if minimum.Known() && here.feet < out.over.feet && (here.feet >= 0 || !math.IsInf(out.over.feet, 1)) {
					out.over = here
				}
			}
		}
		if out.handed || now%(5*time.Second) != 0 || acting != nil {
			continue
		}
		if !asked && now >= a.asksAfter {
			asked = true
			result, err := h.World(world()).Pilot(ctx, "request approach")
			require.NoError(t, err)
			hear(now, result.Transmission)
			continue
		}
		result, err := h.World(world()).WorldChanged(ctx, contract.WorldPositionReport, "")
		require.NoError(t, err)
		hear(now, result.Transmission)
	}
	out.landed = flying.State.OnGround
	return out
}

// sides is an arrival from each of three sides of a field, along the published
// arrivals that pass thirty-five to sixty miles out, as far apart as they come.
// Where a field publishes none on a side, it is sent in straight from there.
func (in *installed) sides(t *testing.T, icao, runway string, altitudeFt float64) []arrivalFlown {
	t.Helper()
	field, found, err := in.dataset.Airport(t.Context(), icao)
	require.NoError(t, err)
	require.True(t, found)
	places := navdata.NewPlaces(in.dataset)
	centre := geo.At(field.LatitudeDeg, field.LongitudeDeg)
	type entry struct {
		bearing float64
		arrival arrivalFlown
	}
	var entries []entry
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSTAR || len(procedure.Runways) > 0 && len(procedure.Path(runway, "")) == 0 {
			continue
		}
		legs, flown := places.Procedure(icao, procedure.Ident, runway)
		if !flown {
			continue
		}
		at := -1
		for i, leg := range legs {
			if out := leg.Fix.DistanceNM(centre); leg.HasFix && out >= 35 && out <= 60 {
				at = i
			}
		}
		if at < 0 || at+1 >= len(legs) || !legs[at+1].HasFix {
			continue
		}
		from := legs[at].Fix
		entries = append(entries, entry{centre.BearingTo(from), arrivalFlown{
			name: icao + " " + procedure.Ident, field: icao, runway: runway, aircraft: "A320", route: procedure.Ident,
			start: motion.State{Position: from, AltitudeFt: altitudeFt, HeadingDeg: from.BearingTo(legs[at+1].Fix), GroundspeedKts: 250},
			legs:  legs[at+1:],
		}})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].arrival.name < entries[j].arrival.name })
	var out []arrivalFlown
	var taken []float64
	for len(out) < 3 && len(entries) > 0 {
		best, apart := -1, 60.0
		for i, candidate := range entries {
			nearest := 180.0
			for _, bearing := range taken {
				nearest = min(nearest, math.Abs(approachTurn(candidate.bearing, bearing)))
			}
			if nearest > apart {
				best, apart = i, nearest
			}
		}
		if best < 0 {
			break
		}
		taken = append(taken, entries[best].bearing)
		out = append(out, entries[best].arrival)
	}
	for _, bearing := range []float64{20, 140, 260, 80, 200, 320} {
		clear := true
		for _, other := range taken {
			clear = clear && math.Abs(approachTurn(bearing, other)) > 60
		}
		if len(out) == 3 || !clear {
			continue
		}
		taken = append(taken, bearing)
		out = append(out, arrivalFlown{name: fmt.Sprintf("%s from %03.0f", icao, bearing), field: icao, runway: runway, aircraft: "A320",
			start: motion.State{Position: centre.Ahead(bearing, 40, time.Hour), AltitudeFt: altitudeFt,
				HeadingDeg: math.Mod(bearing+180, 360), GroundspeedKts: 250}})
	}
	return out
}

func TestArrivalsOverTheRealGround(t *testing.T) {
	in := installation(t)
	anz115, found := navdata.NewPlaces(in.dataset).Procedure("NZQN", "UBDA6B", "23")
	require.True(t, found)
	zulu := zuluAsked
	arrivals := []arrivalFlown{{
		name: "ANZ115", field: "NZQN", runway: "23", aircraft: "A319", route: anz115Route, legs: anz115,
		start: motion.State{Position: geo.At(-44.2090, 168.889), HeadingDeg: 216.6, AltitudeFt: 30360, GroundspeedKts: 400},
		asks:  &zulu, asksAfter: 80 * time.Second,
	}, {
		// A field in mountains, flown in the clear. The scenery paints its
		// runway 14/32 and the cycle calls it 15/33, which is what the dataset
		// calls it too.
		name: "N508SB", field: "MMTG", runway: "33", aircraft: "FA8X", clear: true,
		start: motion.State{Position: geo.At(16.4133, -92.2140), HeadingDeg: 257, AltitudeFt: 19013, GroundspeedKts: 389},
	}}
	for _, field := range []struct {
		icao, runway string
		altitudeFt   float64
		flat         bool
	}{
		{"CYLW", "16", 14000, false}, {"LOWS", "15", 14000, false}, {"KASE", "15", 17000, false}, {"MMTG", "33", 14000, false},
		{"KEGE", "25", 17000, false}, {"LOWI", "26", 17000, false}, {"LSZH", "14", 12000, false}, {"LSGG", "22", 17000, false},
		{"YPPH", "21", 10000, true}, {"CYOW", "25", 10000, true}, {"KMSP", "30L", 10000, true}, {"CYYZ", "05", 10000, true},
	} {
		for _, arrival := range in.sides(t, field.icao, field.runway, field.altitudeFt) {
			arrival.clear = field.icao == "MMTG"
			arrivals = append(arrivals, arrival)
		}
	}
	flat := map[string]bool{"CYOW": true, "KMSP": true, "CYYZ": true, "YPPH": true}
	for _, a := range arrivals {
		t.Run(a.name, func(t *testing.T) {
			require.NoError(t, in.ground.Load(t.Context(), a.start.Position, 90))
			with, without := in.fly(t, a, in.ground), in.fly(t, a, nil)
			for label, flown := range map[string]groundFlight{"with": with, "without": without} {
				t.Logf("%s the ground: %d said, %d alerts, cleared %v, handed %v, landed %v; least height on a vector %v; least over the minimum on one %v; over three degrees where final was joined %v; least anywhere to 3 NM %v",
					label, len(flown.heard), len(flown.alerts), flown.cleared, flown.handed, flown.landed, flown.vectored.String(), flown.over.String(), flown.joined.String(), flown.least.String())
			}
			same := len(with.heard) == len(without.heard)
			for i := range min(len(with.heard), len(without.heard)) {
				same = same && with.heard[i].text == without.heard[i].text
			}
			if flat[a.field] {
				assert.True(t, same, "nothing is different at a flat field")
			}
			cleared := slices.IndexFunc(with.heard, func(line spoken) bool { return strings.Contains(line.text, "cleared localizer") })
			for _, alert := range with.alerts {
				// Innsbruck's localizer comes down at 3.77 degrees, and the
				// aircraft here flies every final at three: it is too low.
				assert.True(t, strings.HasPrefix(a.name, "LOWI") && cleared >= 0 && alert.after > with.heard[cleared].after, alert)
			}
			assert.GreaterOrEqual(t, with.over.feet, -100.0, "under the state's own minimum on a heading: %v", with.over.String())
			if same {
				t.Log("every transmission the same")
				if os.Getenv("ZOAL_ATC_SAID") == "" {
					return
				}
			}
			for label, flown := range map[string]groundFlight{"WITH": with, "WITHOUT": without} {
				var said strings.Builder
				for _, line := range flown.heard {
					fmt.Fprintf(&said, "\n  %6v %6.0f ft  %s  [%s]", line.after, line.altitudeFt, line.text, line.minima)
				}
				t.Logf("%s:%s", label, said.String())
			}
		})
	}
}

// Sinking through its level on a heading of this position's, over the mountains
// beside Aspen and Kelowna, an aircraft is told in time to climb over them.
func TestAnArrivalThatSinksOverTheRealGroundIsTold(t *testing.T) {
	in := installation(t)
	for _, field := range []struct {
		icao, runway string
		altitudeFt   float64
	}{{"CYLW", "16", 14000}, {"KASE", "15", 17000}} {
		for _, a := range in.sides(t, field.icao, field.runway, field.altitudeFt) {
			if a.legs != nil || !strings.HasSuffix(a.name, "140") {
				continue
			}
			t.Run(a.name, func(t *testing.T) {
				a.sinksAfter = 3 * time.Minute
				require.NoError(t, in.ground.Load(t.Context(), a.start.Position, 90))
				flown := in.fly(t, a, in.ground)
				require.Len(t, flown.alerts, 1)
				alert := flown.alerts[0]
				t.Logf("%v, %.0f ft: %s [%s]; least height %v", alert.after, alert.altitudeFt, alert.text, alert.minima, flown.vectored.String())
				assert.Regexp(t, "climb and maintain|immediate safe altitude", alert.text)
				assert.Greater(t, flown.vectored.feet, 0.0)
			})
		}
	}
}
