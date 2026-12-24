// Package atis is the terminal information a field broadcasts: what it says and
// which letter it is saying it under.
//
// Almost none of it is this console's. The weather is the field's own real
// observation — X-Plane downloads per-airport METARs in real-weather mode and
// the plugin already sends the whole file — and the runway is the field's own
// configuration, chosen from its authored flows and that same observation. Both
// were here before this package was.
//
// What is not readable anywhere is the letter. X-Plane publishes an ATIS
// frequency in apt.dat and no ATIS behind it: v1 checked the SDK weather
// sources and the community dataref list and wrote the conclusion down, and the
// shipped plugin reads nothing of the kind either. So the letter is maintained
// here, and the whole design of this package is about maintaining it the way a
// facility does rather than the way a counter does.
//
// A letter means "the conditions I am broadcasting have not changed since you
// last heard me". It is not a version number on the weather. Every METAR
// carries a new observation time and most carry a degree of wind jitter, so a
// letter that advanced whenever the report did would advance every time and
// mean nothing — a pilot reporting information Bravo would be stale before they
// finished saying it. It advances on a material change and on nothing else.
package atis

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Material is the change-detection fingerprint: the categorised facts whose
// change advances the letter. Jitter inside a category does not.
//
// The observation time is deliberately absent. Every new report carries a new
// one, so treating it as material would roll the letter on every single METAR,
// which is exactly the churn this exists to prevent.
type Material struct {
	Runway string
	// WindDirDeg is rounded to ten degrees, and wind under three knots is
	// reported calm and has no direction worth comparing.
	WindDirDeg   int
	WindSpeedKts int
	// WindGustKts is carried because a gust starting or stopping is material
	// even when the mean wind has not moved.
	WindGustKts int
	// Visibility and ceiling are compared by category rather than by value: the
	// numbers that change what a pilot may do are the boundaries, and a ceiling
	// wandering between 2,900 and 3,000 feet is one sky.
	VisibilityCategory int
	CeilingCategory    int
	// AltimeterHundredths is the setting to two decimal places, which is the
	// precision it is said to.
	AltimeterHundredths int
}

// MaterialOf is the fingerprint of one set of conditions.
func MaterialOf(runway string, observation contract.Observation) Material {
	wind := observation.Wind
	material := Material{
		Runway:              strings.ToUpper(strings.TrimSpace(runway)),
		WindSpeedKts:        wind.SpeedKts,
		WindGustKts:         wind.GustKts,
		VisibilityCategory:  visibilityCategory(observation.VisibilityMeters),
		CeilingCategory:     ceilingCategory(observation.CeilingFtAGL()),
		AltimeterHundredths: int(observation.AltimeterInHg*100 + 0.5),
	}
	if wind.Known() {
		material.WindDirDeg = (wind.DirectionDeg + 5) / 10 * 10 % 360
	}
	return material
}

// Fingerprint is the material facts as one comparable string.
func (m *Material) Fingerprint() string {
	return fmt.Sprintf("%s|%d|%d|%d|%d|%d|%d", m.Runway, m.WindDirDeg,
		m.WindSpeedKts, m.WindGustKts, m.VisibilityCategory,
		m.CeilingCategory, m.AltimeterHundredths)
}

// visibilityCategory is the bands that change what a pilot may fly.
//
// The boundaries are the ones that appear in minima rather than round numbers:
// three statute miles is where VFR stops, one mile and a half where most
// approaches do, and a half mile where the rest do.
func visibilityCategory(meters int) int {
	switch {
	case meters <= 0:
		return 0
	case meters < 800:
		return 1
	case meters < 1600:
		return 2
	case meters < 4800:
		return 3
	case meters < 8000:
		return 4
	default:
		return 5
	}
}

// ceilingCategory is the same idea for the sky: zero is no ceiling reported at
// all, which is a category of its own and the commonest one.
func ceilingCategory(ceilingFtAGL int) int {
	switch {
	case ceilingFtAGL <= 0:
		return 0
	case ceilingFtAGL < 200:
		return 1
	case ceilingFtAGL < 500:
		return 2
	case ceilingFtAGL < 1000:
		return 3
	case ceilingFtAGL < 3000:
		return 4
	default:
		return 5
	}
}

// Letters is where the information letter lives.
//
// Redis in production, for the reason every other piece of shared state is
// there: a field has one ATIS and several consoles may be serving it, and two
// of them broadcasting different letters over the same conditions is worse than
// either of them broadcasting none.
type Letters interface {
	// Letter is the current letter for a facility's conditions. The same
	// fingerprint returns the same letter; a different one advances it and
	// stores the new pair, atomically, so two consoles asking at once agree.
	Letter(ctx context.Context, facility, fingerprint string) (string, error)
}

// Channels says where a field publishes its ATIS, and whether it publishes one
// at all. The frequency is from the field's own data; absence means the field
// broadcasts nothing, which is a fact a controller may state.
type Channels interface {
	ATIS(ctx context.Context, airportID string) (contract.FrequencyHz, bool, error)
}

// ChannelsFunc adapts a function to the port.
type ChannelsFunc func(ctx context.Context, airportID string) (contract.FrequencyHz, bool, error)

func (f ChannelsFunc) ATIS(ctx context.Context, airportID string) (contract.FrequencyHz, bool, error) {
	return f(ctx, airportID)
}

// Service assembles the broadcast from the facts and the letter.
type Service struct {
	channels Channels
	weather  contract.Weather
	field    contract.Configuration
	letters  Letters
	// stale is how old an observation may be and still be worth a letter.
	stale time.Duration
	now   func() time.Time
}

// ServiceConfig is what a Service needs. Every port is required except the clock.
type ServiceConfig struct {
	// Field is the runway in use, said in the broadcast. Optional.
	Field contract.Configuration
	// Stale bounds how old an observation may be and still be broadcast. Zero
	// takes the default.
	Stale time.Duration
	Now   func() time.Time
}

// DefaultStale is ninety minutes.
//
// An ATIS is recorded hourly and amended on a material change, so an
// observation older than about an hour and a half is not what the field is
// putting out — it is what the field was putting out before this console lost
// touch with it. The same bound the altimeter uses, for the same reason.
const DefaultStale = 90 * time.Minute

// New is the broadcast of every field that publishes an ATIS channel, from
// its own weather, with the letter kept in letters.
func New(channels Channels, weather contract.Weather, letters Letters, cfg ServiceConfig) (*Service, error) {
	if channels == nil {
		return nil, fmt.Errorf("atis: no published channels")
	}
	if weather == nil {
		return nil, fmt.Errorf("atis: no weather source")
	}
	if letters == nil {
		return nil, fmt.Errorf("atis: nowhere to keep the information letter")
	}
	if cfg.Stale <= 0 {
		cfg.Stale = DefaultStale
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{
		channels: channels, weather: weather, field: cfg.Field,
		letters: letters, stale: cfg.Stale, now: cfg.Now,
	}, nil
}

// Current is the broadcast a field is putting out.
//
// Four answers and they are all different. An error is this console being
// unable to find out, which is never a statement about the field. Not found is
// the field publishing no ATIS at all, which is the one case a controller may
// say so in. Found with no letter is a field that broadcasts one and a console
// with nothing current to put behind it. Found with a letter is the ordinary
// case and the only one a pilot can report back.
func (s *Service) Current(ctx context.Context, airportID string) (contract.Broadcast, bool, error) {
	facility := strings.ToUpper(strings.TrimSpace(airportID))
	if facility == "" {
		return contract.Broadcast{}, false, nil
	}
	frequency, published, err := s.channels.ATIS(ctx, facility)
	if err != nil {
		return contract.Broadcast{}, false, err
	}
	if !published {
		return contract.Broadcast{}, false, nil
	}
	broadcast := contract.Broadcast{Facility: facility, FrequencyHz: frequency}

	observation, reported, err := s.weather.Observed(ctx, facility)
	if err != nil {
		return contract.Broadcast{}, false, err
	}
	if !reported || s.now().Sub(observation.ObservedAt) > s.stale {
		// The field broadcasts an ATIS and this console cannot say what is on
		// it. Said as a broadcast with no letter rather than as no broadcast,
		// because those are different facts and a controller acts differently
		// on each.
		return broadcast, true, nil
	}
	broadcast.ObservedAt = observation.ObservedAt

	// The runway on the broadcast has to be the one Ground will taxi this
	// aircraft to and Tower will clear it onto, so it is read from the same
	// contract.Configuration they read.
	if s.field != nil {
		if inUse, known, err := s.field.InUse(ctx, facility, contract.RunwayQuery{}); err == nil && known {
			broadcast.RunwayInUse = inUse.Runway
		}
	}

	material := MaterialOf(broadcast.RunwayInUse, observation)
	letter, err := s.letters.Letter(ctx, facility,
		material.Fingerprint())
	if err != nil {
		return contract.Broadcast{}, false, err
	}
	broadcast.Letter = letter
	return broadcast, true, nil
}
