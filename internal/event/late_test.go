package event_test

import (
	"bytes"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func TestAWorkerThatIsBehindSaysSoOnceInAWhile(t *testing.T) {
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	now := time.Now().Truncate(time.Millisecond)
	waited := func(d time.Duration) event.Delivery {
		return event.Delivery{EntryID: strconv.FormatInt(now.Add(-d).UnixMilli(), 10) + "-0"}
	}
	var late event.Late

	late.Finished([]event.Delivery{waited(time.Second), {EntryID: "1-0"}, {EntryID: "made up"}}, now)
	late.Say(now, log, "behind")
	assert.Empty(t, said.String(), "nothing waited long")

	late.Finished([]event.Delivery{waited(6 * time.Second), waited(9 * time.Second)}, now)
	late.Say(now, log, "behind")
	assert.Contains(t, said.String(), "msg=behind reports=2 oldest_ms=9000")

	said.Reset()
	late.Note(3, time.Second)
	late.Say(now.Add(9*time.Second), log, "behind")
	assert.Empty(t, said.String(), "it said so a moment ago")
	late.Say(now.Add(10*time.Second), log, "behind")
	assert.Contains(t, said.String(), "reports=3 oldest_ms=1000")
}
