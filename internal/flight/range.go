package flight

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// Hears reports whether this flight hears what is said on a channel to or by
// another: it is addressable there, and within radio range of that aircraft.
//
// On 7 December ACA181, on Ottawa Ground's 121.9, heard a Delta flight push
// back at Memphis and a pilot taxi at Rome, because tuned to the number was all
// that was asked. The range is frequency.Site's.
//
// An aircraft whose position is not known is heard, as it always was.
func (r *Record) Hears(other Record, channel contract.FrequencyHz, freshness time.Duration, now time.Time) bool {
	if !r.Addressable(channel, freshness, now) {
		return false
	}
	site := r.Site()
	return site.Reaches(other.Site(), channel)
}

// Site is where this flight is, as its channel's record keeps it.
func (r *Record) Site() frequency.Site { return frequency.SiteOf(r.Ownship) }

// find is one flight among records. One not there is a flight with no known
// position, which everybody tuned to its channel hears.
func find(records []Record, flightID string) Record {
	for _, record := range records {
		if record.ID == flightID {
			return record
		}
	}
	return Record{ID: flightID}
}

// Listening is every other flight that hears what is said on a channel to or
// by flightID.
func Listening(records []Record, flightID string, channel contract.FrequencyHz, freshness time.Duration, now time.Time) []Record {
	speaker := find(records, flightID)
	var out []Record
	for _, record := range records {
		if record.ID != flightID && record.Hears(speaker, channel, freshness, now) {
			out = append(out, record)
		}
	}
	return out
}
