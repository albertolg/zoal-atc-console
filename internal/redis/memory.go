package redis

import (
	"sync"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// memory is a Redis server inside this process, for a console given no Redis
// address.
//
// Every store here is written against Redis semantics — compare-and-set in
// Lua, consumer groups, pending entries, reclaim, keys that expire — so the
// in-memory form is a Redis server rather than a second implementation of each
// store: the code that runs is the code that runs against a real one. What it
// gives up is everything Redis is here for beyond one process. Nothing survives
// a restart, and a second console cannot share it.
type memory struct {
	server *miniredis.Miniredis
	stop   chan struct{}
	done   sync.WaitGroup
}

// expiryTick is how often the in-process server's clock is advanced. The
// shortest lease anything here takes is seconds long, so a tenth of a second
// late is well inside it.
const expiryTick = 100 * time.Millisecond

func startMemory() (*memory, error) {
	server := miniredis.NewMiniRedis()
	if err := server.Start(); err != nil {
		return nil, err
	}
	m := &memory{server: server, stop: make(chan struct{})}
	// miniredis expires keys only when told time has passed; it does not
	// watch the wall clock itself. Leases, idle TTLs and timers all depend on
	// a key going away on time, so the clock is advanced here.
	m.done.Go(func() {
		ticker := time.NewTicker(expiryTick)
		defer ticker.Stop()
		last := time.Now()
		for {
			select {
			case <-m.stop:
				return
			case now := <-ticker.C:
				server.FastForward(now.Sub(last))
				last = now
			}
		}
	})
	return m, nil
}

func (m *memory) addr() string { return m.server.Addr() }

func (m *memory) close() {
	close(m.stop)
	m.done.Wait()
	m.server.Close()
}
