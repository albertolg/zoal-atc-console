package view

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// WatchEvery is how often a watched stream looks at its model again. The
	// look is server-side and goes to the browser only when the answer moved.
	WatchEvery = 2 * time.Second
	// WatchHeartbeat keeps a quiet stream open through the load balancer and
	// the tunnel in front of it.
	WatchHeartbeat = 15 * time.Second
)

// Stream is a server-sent event stream: the board is pushed to a browser as it
// changes rather than asked for whole every few seconds.
type Stream struct {
	w gin.ResponseWriter
}

// OpenStream begins an event stream. Nothing between here and the browser may
// buffer it or transform it.
func OpenStream(c *gin.Context) *Stream {
	header := c.Writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	return &Stream{w: c.Writer}
}

// Event writes one event, with an id a reconnecting browser sends back as
// Last-Event-ID when there is one. It is not flushed: Flush sends what has
// been written.
func (s *Stream) Event(id, name string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := fmt.Fprintf(s.w, "id: %s\n", id); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, body)
	return err
}

// Heartbeat writes a comment, which keeps the connection open and shows the
// browser nothing.
func (s *Stream) Heartbeat() error {
	_, err := fmt.Fprint(s.w, ": heartbeat\n\n")
	return err
}

// Fail writes an error event.
func (s *Stream) Fail(err error) {
	body, _ := json.Marshal(map[string]string{"error": err.Error()})
	_, _ = fmt.Fprintf(s.w, "event: error\ndata: %s\n\n", body)
	s.Flush()
}

// Flush sends what has been written.
func (s *Stream) Flush() { s.w.Flush() }

// Watch pushes read's answer as event name whenever it changes, until the
// browser goes. The answer is compared as compare makes it, so a clock that
// changes every time does not count as a change; nil compares the answer
// itself. A failed read is sent as an error event and tried again.
func Watch(c *gin.Context, name string, read func(context.Context) (any, error), compare func(any) any) {
	ctx := c.Request.Context()
	stream := OpenStream(c)
	var last []byte
	quiet := time.Now()
	ticker := time.NewTicker(WatchEvery)
	defer ticker.Stop()
	for {
		answer, err := read(ctx)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			stream.Fail(err)
		default:
			compared := answer
			if compare != nil {
				compared = compare(answer)
			}
			body, _ := json.Marshal(compared)
			if !bytes.Equal(body, last) {
				last = body
				if err := stream.Event("", name, answer); err != nil {
					return
				}
				stream.Flush()
				quiet = time.Now()
			} else if time.Since(quiet) >= WatchHeartbeat {
				if err := stream.Heartbeat(); err != nil {
					return
				}
				stream.Flush()
				quiet = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
