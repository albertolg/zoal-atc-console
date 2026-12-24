//go:build load

package transmission_test

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A facility is not one pilot. What a console has to survive is a bank: twenty
// aircraft on the same ground frequency, several of them keying up inside the
// same few seconds, every one of them expecting an answer before they have
// stopped waiting for it.
//
// This is behind a build tag because it is a measurement rather than a
// correctness check, it takes tens of seconds, and it is bounded by whatever
// machine runs it. What it measures is the console's own plumbing — the Redis
// hops and the workers between them — and deliberately not transcription or
// the language model, both of which are fixed here. Those are measured where
// they live; this answers a different question, which is whether the fabric
// between them keeps up when a facility gets busy.
//
//	make test-load
//	ZOAL_ATC_LOAD_FLIGHTS=50 make test-load
func TestAFacilityUnderABankOfArrivals(t *testing.T) {
	flights := 20
	if requested := os.Getenv("ZOAL_ATC_LOAD_FLIGHTS"); requested != "" {
		parsed, err := strconv.Atoi(requested)
		require.NoError(t, err, "ZOAL_ATC_LOAD_FLIGHTS")
		flights = parsed
	}
	f := newFacility(t, "San Francisco Ground, radio check")

	// Connected and tuned before any of them speaks. A pilot cannot be answered
	// until the projection has seen their radio, and that is a separate
	// consumer of a separate stream: waiting for it here measures the turn
	// rather than the check-in.
	aircraft := make([]*aircraft, flights)
	for i := range aircraft {
		id := fmt.Sprintf("load-%03d", i)
		a := f.dial()
		a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: id})
		a.say(tunedTo(groundChannelMHz))
		requireTunedTo(t, f, id, groundChannelMHz)
		aircraft[i] = a
	}

	// And then they all key up, which is the part that is not realistic and is
	// the point: a facility that survives everybody talking at once survives
	// anything gentler.
	answered := make([]time.Duration, flights)
	heard := make([]bool, flights)
	var wg sync.WaitGroup
	start := time.Now()
	for i, a := range aircraft {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keyed := time.Now()
			a.transmit(1)
			frame, spoke := a.hearRadio(60 * time.Second)
			if !spoke {
				return
			}
			if _, ok := frame.(*wire.ATCReply); !ok {
				return
			}
			heard[i], answered[i] = true, time.Since(keyed)
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	silent := []int{}
	waits := []time.Duration{}
	for i, ok := range heard {
		if !ok {
			silent = append(silent, i)
			continue
		}
		waits = append(waits, answered[i])
	}
	sort.Slice(waits, func(i, j int) bool { return waits[i] < waits[j] })
	if len(waits) > 0 {
		var total time.Duration
		for _, wait := range waits {
			total += wait
		}
		t.Logf("%d flights, all answered in %s", flights, elapsed.Round(time.Millisecond))
		t.Logf("wait for a reply: median %s, p95 %s, worst %s, mean %s",
			waits[len(waits)/2].Round(time.Millisecond),
			waits[min(len(waits)-1, len(waits)*95/100)].Round(time.Millisecond),
			waits[len(waits)-1].Round(time.Millisecond),
			(total / time.Duration(len(waits))).Round(time.Millisecond))
	}

	// The assertion is not a latency budget, which would be a claim about the
	// machine rather than the console. It is that nobody was left unanswered:
	// a pilot who keys up and hears nothing is the failure this whole path
	// exists to avoid, and it is the one that only appears under load.
	assert.Empty(t, silent, "%d of %d pilots were never answered", len(silent), flights)
}
