package fleet

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// TestMeasureRestingAircraft asks what restingCap parked aircraft cost the console that
// flies them: processor time here and in Redis, Redis commands, and position reports,
// beside the same number parked with a pilot aboard. A measurement, not a check. Nothing
// else may use the tests' Redis meanwhile.
//
//	ZOAL_ATC_MEASURE_RESTING=1
func TestMeasureRestingAircraft(t *testing.T) {
	if os.Getenv("ZOAL_ATC_MEASURE_RESTING") == "" {
		t.Skip("ZOAL_ATC_MEASURE_RESTING=1 measures what the aircraft at rest cost")
	}
	const watched = 60 * time.Second
	for _, c := range []struct {
		name       string
		aircraft   int
		unattended bool
	}{{"none", 0, true}, {"resting", restingCap, true}, {"with a pilot aboard", restingCap, false}} {
		t.Run(c.name, func(t *testing.T) {
			r := spawnedOver(t, spawnedNoon)
			r.pilotAt(worldWest, true, 0)
			r.asTheConsoleRuns(t)
			for i := range c.aircraft {
				id := fmt.Sprintf("%sstand:%d", aipilot.IDPrefix, i)
				aircraft := aipilot.Aircraft{FlightID: id, Callsign: fmt.Sprintf("ACA%d", i), ICAOType: "BCS3", ModeS: r.nextModeS(), Unattended: c.unattended}
				r.fleet.add(id, motion.Parked(motion.At(45.05, -75+float64(i)/500), 0, 0, motion.PerformanceOf("BCS3")), "", "", nil, wire.TelemetrySnapshot{})
				require.NoError(t, r.cockpit.Board(t.Context(), aircraft, r.fleet.position(id)))
				if c.unattended {
					r.fleet.rest(id)
					r.adopt(id, spawnedAs{Timetable: int64(1000 + i), Rest: &rest{Since: time.Now()}})
				}
				r.roster.boarded(aircraft)
			}
			go func() { _ = r.fleet.run(t.Context()) }()
			go func() { _ = r.pilots.Run(t.Context()) }()
			go func() { _ = r.cockpit.Run(t.Context()) }()
			go func() { _ = r.console.holder.run(t.Context()) }()
			time.Sleep(3 * time.Second)

			info := func(section, field string) float64 {
				text, err := r.client.Raw().Info(t.Context(), section).Result()
				require.NoError(t, err)
				for line := range strings.Lines(text) {
					if value, found := strings.CutPrefix(strings.TrimSpace(line), field+":"); found {
						n, err := strconv.ParseFloat(value, 64)
						require.NoError(t, err)
						return n
					}
				}
				t.Fatalf("no %s", field)
				return 0
			}
			reports := func() float64 {
				n, err := r.client.Raw().XInfoStream(t.Context(), r.client.Key("stream", gateway.TelemetryStream)).Result()
				if err != nil {
					return 0
				}
				return float64(n.EntriesAdded)
			}
			spent := func() float64 {
				var use syscall.Rusage
				require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &use))
				return float64(use.Utime.Sec+use.Stime.Sec) + float64(use.Utime.Usec+use.Stime.Usec)/1e6
			}
			redisSpent := func() float64 { return info("cpu", "used_cpu_user") + info("cpu", "used_cpu_sys") }
			cpu, redisCPU, commands, told := spent(), redisSpent(), info("stats", "total_commands_processed"), reports()
			bytesIn := info("stats", "total_net_input_bytes") + info("stats", "total_net_output_bytes")
			time.Sleep(watched)
			per := watched.Seconds()
			t.Logf("%s: %d aircraft: console %.2f%% of a core, Redis %.2f%%, %.0f Redis commands/s, %.0f kB/s to and from Redis, %.1f position reports/s",
				c.name, c.aircraft, (spent()-cpu)/per*100, (redisSpent()-redisCPU)/per*100,
				(info("stats", "total_commands_processed")-commands)/per,
				(info("stats", "total_net_input_bytes")+info("stats", "total_net_output_bytes")-bytesIn)/per/1000, (reports()-told)/per)
		})
	}
}

// asTheConsoleRuns gives the rig leases that last, and are renewed, as long as the
// console's: a test's are short, and renewing them would be most of what is measured.
func (r *spawnedRig) asTheConsoleRuns(t *testing.T) {
	t.Helper()
	own, err := redisstore.NewOwnershipStore(r.client, "console-a", 0)
	require.NoError(t, err)
	r.fleet.drawn = redisstore.NewTrafficStore(r.client)
	r.pilots, r.cockpit, err = aipilot.NewPilots(own, redisstore.NewStreams(r.client), aipilot.CockpitConfig{Consumer: "console-a", KeepOnStop: true},
		aipilot.PilotsConfig{Fly: r.fleet.obey}, nil)
	require.NoError(t, err)
	h := r.console.holder
	h.pilots, h.cockpit = r.pilots, r.cockpit
	h.renewEvery = redisstore.DefaultLeaseTTL / 3
}

// BenchmarkClearStands is one tick's look at whether the arrivals have gates, at a field
// as large as Denver with restingCap aircraft at rest and ten coming in.
func BenchmarkClearStands(b *testing.B) {
	s := &spawner{fleet: newSky(nil, nil)}
	s.reset()
	airport := &navdata.Airport{}
	for i := range 220 {
		airport.Stands = append(airport.Stands, navdata.Stand{Name: fmt.Sprintf("G%d", i), LatitudeDeg: 45 + float64(i%20)*0.0005,
			LongitudeDeg: -75 + float64(i/20)*0.003, Width: "C", Kind: "gate", Operation: "airline"})
	}
	for i := range restingCap {
		id, stand := fmt.Sprintf("ai:stand:%d", i), airport.Stands[i*3]
		s.fleet.add(id, standingOn(stand, airport, "BCS3"), "WEST", "", nil, wire.TelemetrySnapshot{})
		s.adopt(id, spawnedAs{Timetable: int64(i + 1), Stand: [2]string{"WEST", stand.Name}, Rest: &rest{}})
	}
	types := make([]string, 10)
	for b.Loop() {
		s.clearFor(b.Context(), "WEST", airport, nil, types)
	}
}
