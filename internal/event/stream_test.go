package event_test

import (
	"testing"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func TestDeliveryWrittenAtReadsTheStoreClock(t *testing.T) {
	at, ok := (&event.Delivery{EntryID: "1795057661672-0"}).WrittenAt()
	if !ok || !at.Equal(time.UnixMilli(1795057661672)) {
		t.Fatalf("WrittenAt = %v, %v", at, ok)
	}
	// A hand-written test ID carries no time, and nothing else is a stamp.
	for _, id := range []string{"1-0", "", "not-an-id", "1795057661672"} {
		if _, ok := (&event.Delivery{EntryID: id}).WrittenAt(); ok {
			t.Fatalf("WrittenAt(%q) claimed a time", id)
		}
	}
}
