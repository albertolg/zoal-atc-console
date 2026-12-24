package fleet

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// measureDate is the date the measurement reads the timetable on: the day
// flown from is whichever was recorded on its weekday.
var measureDate = time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)

// measuredWorld opens what a measurement reads: the navdata dataset in the
// Redis at ZOAL_ATC_REDIS, the stations in it, and the timetable at
// ZOAL_ATC_TIMETABLE or its default path.
func measuredWorld(t *testing.T) (*navdata.Dataset, *routing.Directory, *timetable.Timetable) {
	t.Helper()
	ctx := t.Context()
	addr := os.Getenv("ZOAL_ATC_REDIS")
	require.NotEmpty(t, addr, "ZOAL_ATC_REDIS is the Redis holding the navdata dataset to read")
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: addr, Prefix: "atc"})
	require.NoError(t, err)
	dataset, err := navdata.Open(ctx, redisstore.NewNavdataStore(client, 0, 0))
	require.NoError(t, err)
	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{})
	require.NoError(t, err)
	path := os.Getenv("ZOAL_ATC_TIMETABLE")
	if path == "" {
		path = timetable.DefaultPath()
	}
	day, err := timetable.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = day.Close() })
	return dataset, directory, day
}

// TestMeasureAloftCaptures puts every flight in the air across the day, at
// two-hour steps, through both ways of choosing a captured flight's channel:
// the smallest volume over it, as before, and the leg it is flying
// (captureStation). For each it asks who a cold call on that channel reaches,
// which is the question #1181 was found with. A measurement, not a check: it
// reads the live dataset (read only) and the routed timetable.
//
//	ZOAL_ATC_MEASURE_CAPTURE=1 ZOAL_ATC_REDIS=<address> [ZOAL_ATC_TIMETABLE=<file>]
//
// The address is always given: the dataset is the live console's, and nothing
// reads the store pilots are flying on without being told to.
func TestMeasureAloftCaptures(t *testing.T) {
	if os.Getenv("ZOAL_ATC_MEASURE_CAPTURE") == "" {
		t.Skip("ZOAL_ATC_MEASURE_CAPTURE=1 measures where flights caught aloft are tuned")
	}
	ctx := t.Context()
	dataset, directory, day := measuredWorld(t)

	var cells []timetable.Cell
	for lat := -45; lat < 45; lat++ {
		for lon := -90; lon < 90; lon++ {
			cells = append(cells, timetable.Cell{Lat: lat, Lon: lon})
		}
	}
	point := func(icao string) *motion.Point {
		field, found, err := dataset.Airport(ctx, icao)
		if err != nil || !found || field == nil {
			return nil
		}
		at := motion.At(field.LatitudeDeg, field.LongitudeDeg)
		return &at
	}

	type change struct{ before, after string }
	transitions := map[change]int{}
	misreached := map[string][]string{}
	var total, caught, before, unreached, oldMisreached, newMisreached int
	for step := time.Duration(0); step < timetable.Day; step += 2 * time.Hour {
		var airborne []timetable.Flight
		for i := 0; i < len(cells); i += 4000 {
			chunk, err := day.Airborne(ctx, measureDate.Add(step), cells[i:min(i+4000, len(cells))])
			require.NoError(t, err)
			airborne = append(airborne, chunk...)
		}
		seen := map[int64]bool{}
		for n, f := range airborne {
			if seen[f.ID] || n%20 != 0 {
				continue
			}
			seen[f.ID] = true
			track, err := day.Track(ctx, f.ID)
			if err != nil {
				continue
			}
			since := ((step-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
			p, ok := track.At(since)
			if !ok || p.AltFt == nil || p.GroundspeedKts == nil || *p.AltFt < 1500 {
				continue
			}
			total++
			at, altitude := motion.At(p.LatDeg, p.LonDeg), float64(*p.AltFt)

			old := "not caught"
			if owner, found, err := dataset.ControllingFacility(ctx, p.LatDeg, p.LonDeg, altitude); err == nil && found && owner.Channel() != 0 {
				if owner.Role != contract.RoleTower || airportID(owner.ICAO) == airportID(f.Destination) {
					old, before = string(owner.Role), before+1
					ownship := contract.AircraftState{LatitudeDeg: p.LatDeg, LongitudeDeg: p.LonDeg, AltitudeFtMSL: altitude}
					if reached, ok, err := directory.AddresseeAloft(ctx, "", owner.Channel(), ownship); err == nil && (!ok || reached.Role != owner.Role) {
						oldMisreached++
					}
				}
			}
			ends := routeEnds{Origin: f.Origin, Destination: f.Destination,
				DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway}
			fixes := filedRouteFixes(ctx, dataset, at, f.Route, ends)
			if origin := point(f.Origin); origin != nil {
				fixes = filedRouteFixes(ctx, dataset, *origin, f.Route, ends)
			}
			toward := leg(capturePath(point(f.Origin), point(f.Destination), fixes), at, p.VerticalSpeedFPM)
			tuned, found, err := captureStation(ctx, dataset, directory, f, at, altitude, toward)
			require.NoError(t, err)
			now := "not caught"
			if found {
				now = string(tuned.Role)
				caught++
			}
			transitions[change{old, now}]++
			if !found {
				continue
			}
			ownship := contract.AircraftState{LatitudeDeg: p.LatDeg, LongitudeDeg: p.LonDeg, AltitudeFtMSL: altitude}
			reached, ok, err := directory.AddresseeAloft(ctx, "", tuned.Channel, ownship)
			require.NoError(t, err)
			switch {
			case !ok:
				unreached++
				misreached["nobody"] = append(misreached["nobody"], fmt.Sprintf("%s %s→%s %.2f,%.2f %.0f ft %s: %s %d",
					f.Callsign, f.Origin, f.Destination, p.LatDeg, p.LonDeg, altitude, toward, tuned.ID, tuned.Channel))
			case reached.Role != tuned.Role:
				newMisreached++
				key := fmt.Sprintf("%s reaches %s", tuned.Role, reached.Role)
				misreached[key] = append(misreached[key], fmt.Sprintf("%s %s→%s %.2f,%.2f %.0f ft %s: %s %d reached %s",
					f.Callsign, f.Origin, f.Destination, p.LatDeg, p.LonDeg, altitude, toward, tuned.ID, tuned.Channel, reached.ID))
			}
		}
	}

	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "%d airborne positions; caught before %d, now %d\n\n| Before | Now | Flights |\n|---|---|---|\n", total, before, caught)
	keys := make([]change, 0, len(transitions))
	for k := range transitions {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return transitions[keys[i]] > transitions[keys[j]] })
	for _, k := range keys {
		_, _ = fmt.Fprintf(&b, "| %s | %s | %d |\n", k.before, k.after, transitions[k])
	}
	_, _ = fmt.Fprintf(&b, "\nA cold call on the chosen channel reaches another role or nobody: before %d, now %d\n",
		oldMisreached, newMisreached+unreached)
	names := make([]string, 0, len(misreached))
	for k := range misreached {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		_, _ = fmt.Fprintf(&b, "\n%s: %d\n", k, len(misreached[k]))
		for i, line := range misreached[k] {
			if i == 8 {
				break
			}
			_, _ = fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	t.Log("\n" + b.String())
}
