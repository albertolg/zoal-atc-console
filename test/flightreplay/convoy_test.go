//go:build flight

// Several controllable aircraft on one route, one console.
//
// Every other replay is one pilot and whatever other traffic they
// happened to meet. This one is several clients at once: a captured flight and
// copies of it, each its own aircraft, flying the same path a few minutes
// apart and saying the same things. What it shows is what the facility says to
// several of its own aircraft in the same sky — whether Ground and Tower
// sequence them, and whether anybody between the runway and the destination
// does anything about two of them on one route.
//
// It is an instrument and not a gate, for the reasons the single-flight replay
// gives, and one more: a copy flies its recording whatever it is told, so a
// controller who did separate two aircraft would not see them separate. Read
// the transcript next to the spacing.
package flightreplay_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
	"github.com/x-z7a/zoal-atc-console/test/flightreplay"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// follower is one copy in the convoy.
type follower struct {
	callsign string
	behind   time.Duration
	// speed is how much faster than the original it flies once airborne, and
	// taxi how much faster it taxis.
	speed, taxi float64
}

// convoy is who follows the captured flight, how far behind whoever is in front
// of them, and how fast. By default AC22 is two minutes behind AC21 and faster
// in the air; AC23 is five behind AC22 and taxis a quarter slower; AC24 is one
// behind AC23, faster in the air and a quarter faster on the ground, so it
// catches AC23 on the taxiway and has to be sequenced behind it onto the
// runway. ZOAL_ATC_CONVOY overrides it as a list of CALLSIGN:offset followed by
// any of "fast" (a random ten to fifteen percent, drawn from
// ZOAL_ATC_CONVOY_SEED), "+N%" in the air, and "taxi+N%" or "taxi-N%".
func convoy(t *testing.T) []follower {
	spec := env("ZOAL_ATC_CONVOY", "AC22:2m:fast,AC23:5m:taxi-25%,AC24:1m:fast:taxi+25%")
	seed, err := strconv.ParseInt(env("ZOAL_ATC_CONVOY_SEED", "1"), 10, 64)
	require.NoError(t, err)
	draw := rand.New(rand.NewSource(seed))
	percent := func(text string) float64 {
		value, err := strconv.ParseFloat(strings.TrimSuffix(text, "%"), 64)
		require.NoError(t, err, "a speed is a percentage, got %q", text)
		return 1 + value/100
	}
	var out []follower
	for _, part := range strings.Split(spec, ",") {
		fields := strings.Split(strings.TrimSpace(part), ":")
		require.GreaterOrEqual(t, len(fields), 2, "ZOAL_ATC_CONVOY wants CALLSIGN:offset[:...], got %q", part)
		behind, err := time.ParseDuration(fields[1])
		require.NoError(t, err)
		next := follower{callsign: strings.ToUpper(fields[0]), behind: behind, speed: 1, taxi: 1}
		for _, option := range fields[2:] {
			option = strings.ToLower(strings.TrimSpace(option))
			switch {
			case option == "":
			case option == "fast":
				next.speed = 1.10 + draw.Float64()*0.05
			case strings.HasPrefix(option, "taxi"):
				next.taxi = percent(strings.TrimPrefix(option, "taxi"))
			case strings.HasPrefix(option, "+") || strings.HasPrefix(option, "-"):
				next.speed = percent(option)
			default:
				t.Fatalf("ZOAL_ATC_CONVOY option %q is not fast, +N%%, taxi+N%% or taxi-N%%", option)
			}
		}
		out = append(out, next)
	}
	return out
}

func TestFlyAConvoy(t *testing.T) {
	fixture := os.Getenv("ZOAL_ATC_REPLAY_FLIGHT")
	if fixture == "" {
		t.Skip("ZOAL_ATC_REPLAY_FLIGHT names the captured flight the convoy copies")
	}
	original, err := flightreplay.Load(fixture)
	require.NoError(t, err)
	if until := os.Getenv("ZOAL_ATC_REPLAY_UNTIL"); until != "" {
		cut, err := time.Parse(time.RFC3339, until)
		require.NoError(t, err, "ZOAL_ATC_REPLAY_UNTIL is an RFC 3339 time")
		original = original.Until(cut)
	}

	// On flight time: a pause parks the original where its copies would catch
	// it up.
	original, pauses := original.WithoutPauses()
	for _, pause := range pauses {
		t.Logf("simulator paused %s to %s, taken out", pause.From.Format("15:04:05"), pause.To.Format("15:04:05"))
	}

	flights := []*flightreplay.Flight{original}
	offset := time.Duration(0)
	for i, next := range convoy(t) {
		offset += next.behind
		copied, err := original.Copy(flightreplay.CopyAs{
			Callsign:  next.callsign,
			FlightID:  fmt.Sprintf("%s-%s", original.FlightID(), strings.ToLower(next.callsign)),
			ModeS:     0x700000 + i + 1,
			Offset:    offset,
			Speed:     next.speed,
			TaxiSpeed: next.taxi,
		})
		require.NoError(t, err)
		t.Logf("%s starts %s after the original, taxis %+.0f%%, flies %+.1f%%",
			next.callsign, offset, (next.taxi-1)*100, (next.speed-1)*100)
		flights = append(flights, copied)
	}

	xplane := os.Getenv("ZOAL_ATC_XPLANE")
	if xplane == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		xplane = filepath.Join(home, "X-Plane 12")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()
	prefix := os.Getenv("ZOAL_ATC_REPLAY_PREFIX")
	if prefix == "" {
		prefix = redistest.Prefix(t)
	}
	t.Logf("redis prefix %s", prefix)

	console, err := flightreplay.Start(ctx, flightreplay.Config{
		Redis: redistest.Addr(), Prefix: prefix, XPlane: xplane,
		LLM:     llmtest.Config(),
		Started: original.Started(),
	}, nil)
	require.NoError(t, err)
	defer console.Close()

	reports, err := console.PlayAll(ctx, flights, flightreplay.Settle{})
	require.NoError(t, err)
	for _, failure := range console.Stopped() {
		t.Errorf("a component stopped before the flights ended: %s", failure.String())
	}

	callsigns := make([]string, len(flights))
	for i, flight := range flights {
		callsigns[i] = flight.Plan.Callsign
	}
	t.Log("\n" + frequency(callsigns, reports))
	for i, report := range reports {
		t.Logf("%s: %d turns in, %d out, %d acknowledged", callsigns[i],
			report.Turns, report.Spoken, report.Acknowledged)
	}
	t.Log("\n" + runway(callsigns, reports))
	t.Log("\n" + spacing(flightreplay.Measure(flights), callsigns, reports))
}

// runway is the departure sequence as Tower and Ground said it: every hold
// short, line up and wait, and takeoff clearance, in order. With aircraft a
// minute apart, the next one should be lined up while the one in front rolls,
// not held short.
func runway(callsigns []string, reports []*flightreplay.Report) string {
	type said struct {
		who  string
		line flightreplay.Line
	}
	var sequence []said
	for i, report := range reports {
		for _, line := range report.Lines {
			text := strings.ToLower(line.Text)
			if line.IsPilot {
				continue
			}
			if strings.Contains(text, "line up and wait") || strings.Contains(text, "cleared for takeoff") ||
				strings.Contains(text, "hold short") || strings.Contains(text, "traffic") && line.OnGround {
				sequence = append(sequence, said{callsigns[i], line})
			}
		}
	}
	sort.SliceStable(sequence, func(i, j int) bool { return sequence[i].line.At.Before(sequence[j].line.At) })
	var b strings.Builder
	b.WriteString("runway sequence\n")
	lineups := 0
	for _, entry := range sequence {
		if strings.Contains(strings.ToLower(entry.line.Text), "line up and wait") {
			lineups++
		}
		fmt.Fprintf(&b, "  %s %-6s %-7s %s\n", entry.line.At.Format("15:04:05"), entry.who,
			strings.ToUpper(entry.line.Speaker), entry.line.Text)
	}
	fmt.Fprintf(&b, "%d line up and wait\n", lineups)
	return b.String()
}

// frequency is every aircraft's transcript on one clock, which is what the
// facility sounded like.
func frequency(callsigns []string, reports []*flightreplay.Report) string {
	type said struct {
		who  string
		line flightreplay.Line
	}
	var all []said
	for i, report := range reports {
		for _, line := range report.Lines {
			all = append(all, said{callsigns[i], line})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].line.At.Before(all[j].line.At) })
	var b strings.Builder
	b.WriteString("     time     aircraft where          who        said\n")
	for _, entry := range all {
		where := " on ground"
		if !entry.line.OnGround {
			where = fmt.Sprintf("%7.0f ft", entry.line.AltitudeFt)
		}
		mark := " "
		if !entry.line.IsPilot && !entry.line.Delivered {
			mark = "!"
		}
		fmt.Fprintf(&b, "%s %s %-8s %s %-10s %s\n", mark, entry.line.At.Format("15:04:05"),
			entry.who, where, strings.ToUpper(entry.line.Speaker), entry.line.Text)
	}
	return b.String()
}

// spacing is how close they came, and for every loss of separation what the
// facility said to either aircraft in the three minutes before it began.
func spacing(measured flightreplay.Separation, callsigns []string, reports []*flightreplay.Report) string {
	index := map[string]int{}
	for i, callsign := range callsigns {
		index[callsign] = i
	}
	var b strings.Builder
	b.WriteString("closest approach, per pair\n")
	for _, closest := range measured.Closest {
		fmt.Fprintf(&b, "  %s/%s  airborne %.1f NM (%.0f ft apart) at %s; on the ground %.0f m at %s\n",
			closest.A, closest.B, closest.AirborneNM, closest.AirborneVerticalFt,
			closest.AirborneAt.Format("15:04:05"), closest.GroundMeters, closest.GroundAt.Format("15:04:05"))
	}
	if len(measured.GroundConflicts) == 0 {
		b.WriteString("no ground conflict\n")
	} else {
		fmt.Fprintf(&b, "%d ground conflicts (within %d m, one taxiing)\n", len(measured.GroundConflicts), 150)
		for _, conflict := range measured.GroundConflicts {
			fmt.Fprintf(&b, "  %s/%s  %s to %s: %.0f m at closest\n", conflict.A, conflict.B,
				conflict.From.Format("15:04:05"), conflict.To.Format("15:04:05"), conflict.ClosestMeters)
			for _, who := range []string{conflict.A, conflict.B} {
				for _, line := range reports[index[who]].Lines {
					if line.IsPilot || line.At.Before(conflict.From.Add(-2*time.Minute)) || line.At.After(conflict.To) {
						continue
					}
					fmt.Fprintf(&b, "      %s to %s: %s\n", line.Speaker, who, line.Text)
				}
			}
		}
	}
	if len(measured.Losses) == 0 {
		b.WriteString("no loss of separation\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%d losses of separation\n", len(measured.Losses))
	for _, loss := range measured.Losses {
		fmt.Fprintf(&b, "  %s/%s  %s to %s: %.1f NM and %.0f ft at closest (minimum %.0f NM or 1000 ft)\n",
			loss.A, loss.B, loss.From.Format("15:04:05"), loss.To.Format("15:04:05"),
			loss.ClosestNM, loss.VerticalFt, loss.MinimumNM)
		for _, who := range []string{loss.A, loss.B} {
			for _, line := range reports[index[who]].Lines {
				if line.IsPilot || line.At.Before(loss.From.Add(-3*time.Minute)) || line.At.After(loss.To) {
					continue
				}
				fmt.Fprintf(&b, "      %s to %s: %s\n", line.Speaker, who, line.Text)
			}
		}
	}
	return b.String()
}
