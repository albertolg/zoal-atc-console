package gateway_test

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// A socket on which neither side has anything to say is still written to, so
// a router between them does not forget it: on 5 December a pilot whose
// simulator sent no telemetry was dropped every 126 seconds. The console pings
// a quiet socket, never before the aircraft has spoken, and keeps a socket
// whose client, like the shipped one, never answers.
func TestAQuietSocketIsPingedAndKept(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{Keepalive: 100 * time.Millisecond})
	address, err := url.Parse(f.http.URL)
	require.NoError(t, err)
	conn, err := net.Dial("tcp", address.Host)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	// The shipped client's handshake, byte for byte.
	_, err = io.WriteString(conn, "GET "+gateway.Path+" HTTP/1.1\r\nHost: "+address.Host+"\r\n"+
		"Upgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	require.NoError(t, err)
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(status, "HTTP/1.1 101"), status)
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		if line == "\r\n" {
			break
		}
	}

	// Nothing, ping included, before the aircraft speaks.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(400*time.Millisecond)))
	_, err = reader.ReadByte()
	require.Error(t, err, "the console wrote before the aircraft said anything")

	hello := []byte(`{"type":"hello","protocol":3,"client_id":"quiet-cockpit"}`)
	mask := [4]byte{1, 2, 3, 4}
	frame := []byte{0x81, 0x80 | byte(len(hello))}
	frame = append(frame, mask[:]...)
	for i, b := range hello {
		frame = append(frame, b^mask[i%4])
	}
	_, err = conn.Write(frame)
	require.NoError(t, err)

	// Read for a second, answering nothing.
	pings, closed := 0, false
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	for {
		header := make([]byte, 2)
		if _, err := io.ReadFull(reader, header); err != nil {
			break
		}
		length := uint64(header[1] & 0x7F)
		switch length {
		case 126:
			ext := make([]byte, 2)
			_, err = io.ReadFull(reader, ext)
			require.NoError(t, err)
			length = uint64(binary.BigEndian.Uint16(ext))
		case 127:
			ext := make([]byte, 8)
			_, err = io.ReadFull(reader, ext)
			require.NoError(t, err)
			length = binary.BigEndian.Uint64(ext)
		}
		_, err = io.CopyN(io.Discard, reader, int64(length))
		require.NoError(t, err)
		switch header[0] & 0x0F {
		case 0x9:
			pings++
		case 0x8:
			closed = true
		}
	}
	assert.False(t, closed, "the console closed a socket that did not answer its pings")
	assert.GreaterOrEqual(t, pings, 3, "a quiet socket was not pinged")
}
