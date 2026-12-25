package redis

import (
	"sync"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// memory is a Redis server inside this process, for a console given no Redis
// address.
//
// The stores depend on Redis semantics (Lua scripts, consumer groups, pending
// entries, reclaim, expiry), so running a server in process lets the same store
// code run unchanged. Nothing survives a restart, and a second console cannot
// share it.
type memory struct {
	server *miniredis.Miniredis
	stop   chan struct{}
	done   sync.WaitGroup
}

// expiryTick is how often the in-process server's clock is advanced. The leases
// taken here last seconds, so expiring a tenth of a second late is harmless.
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
