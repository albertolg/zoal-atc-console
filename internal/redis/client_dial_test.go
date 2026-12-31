package redis

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A path is a Unix socket, and anything else a TCP address.
func TestAnAddressThatIsAPathIsAUnixSocket(t *testing.T) {
	for addr, want := range map[string][2]string{
		"redis:6379":              {"tcp", "redis:6379"},
		"127.0.0.1:6380":          {"tcp", "127.0.0.1:6380"},
		"/sock/redis.sock":        {"unix", "/sock/redis.sock"},
		"unix:///sock/redis.sock": {"unix", "/sock/redis.sock"},
		"unix://redis.sock":       {"unix", "redis.sock"},
	} {
		network, address := dial(addr)
		assert.Equal(t, want, [2]string{network, address}, addr)
	}
}
