// Package atis is the terminal information a field broadcasts: what it says and
// which letter it is saying it under.
//
// The weather is the field's own real observation, from the METAR files the
// simulator uses, and the runway is the field's own configuration, chosen from
// its authored flows and that same observation.
//
// The letter is not published anywhere: X-Plane has an ATIS frequency in
// apt.dat and no ATIS behind it. So the letter is maintained here.
//
// A letter means that the conditions being broadcast have not changed since the
// pilot last heard them. Every METAR carries a new observation time and most
// carry a little wind jitter, so a letter that advanced with every report would
// mean nothing. It advances on a material change and on nothing else.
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
// The observation time is deliberately absent, because every report carries a
// new one and would advance the letter.
type Material struct {
	Runway string
	// WindDirDeg is rounded to ten degrees, and zero where a calm or variable
	// wind has no direction to compare.
	WindDirDeg   int
	WindSpeedKts int
	// WindGustKts is carried because a gust starting or stopping is material
	// even when the mean wind has not moved.
	WindGustKts int
	// Visibility and ceiling are compared by category rather than by value,
	// because what changes what a pilot may do is crossing a boundary.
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

// named is the runways a broadcast names as one string, so that a change of any of them is
// a new letter.
func named(runways contract.FieldRunways) string {
	if runway, one := runways.One(); one {
		return runway
	}
	return strings.Join(runways.Landing, ",") + "/" + strings.Join(runways.Departing, ",")
}

// Fingerprint is the material facts as one comparable string.
func (m *Material) Fingerprint() string {
	return fmt.Sprintf("%s|%d|%d|%d|%d|%d|%d", m.Runway, m.WindDirDeg,
		m.WindSpeedKts, m.WindGustKts, m.VisibilityCategory,
		m.CeilingCategory, m.AltimeterHundredths)
}

// visibilityCategory is the bands that change what a pilot may fly, in metres.
// The boundaries are about a half mile, one mile, three miles and five miles;
// three statute miles is the basic VFR minimum.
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

// ceilingCategory is the bands for the ceiling, in feet above the ground. Zero
// is no ceiling reported, a category of its own.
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

// Letters is where the information letter lives. It is shared state, Redis in
// production, because a field has one ATIS and several consoles may serve it:
// they must not broadcast different letters over the same conditions.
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

// ServiceConfig is what a Service may be given besides its required ports.
type ServiceConfig struct {
	// Field is the runway in use, said in the broadcast. Optional.
	Field contract.Configuration
	// Stale bounds how old an observation may be and still be broadcast. Zero
	// takes the default.
	Stale time.Duration
	Now   func() time.Time
}

// DefaultStale is ninety minutes. An ATIS is recorded hourly and amended on a
// material change, so an older observation is not what the field is
// broadcasting now.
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
// There are four answers. An error is this console being unable to find out,
// which says nothing about the field. Not found is the field publishing no ATIS
// at all, the one case a controller may say so in. Found with no letter is a
// field that broadcasts one and a console with nothing current to put behind
// it. Found with a letter is the ordinary case and the only one a pilot can
// report back.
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
		// it: a broadcast with no letter, which a controller treats differently
		// from no broadcast.
		return broadcast, true, nil
	}
	broadcast.ObservedAt = observation.ObservedAt

	// The runway on the broadcast has to be the one Ground will taxi this
	// aircraft to and Tower will clear it onto, so it is read from the same
	// contract.Configuration they read.
	if s.field != nil {
		if inUse, known, err := s.field.InUse(ctx, facility, contract.RunwayQuery{}); err == nil && known {
			broadcast.Runways = inUse.Field()
		}
	}

	material := MaterialOf(named(broadcast.Runways), observation)
	letter, err := s.letters.Letter(ctx, facility,
		material.Fingerprint())
	if err != nil {
		return contract.Broadcast{}, false, err
	}
	broadcast.Letter = letter
	return broadcast, true, nil
}
