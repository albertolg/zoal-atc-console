package contract

import (
	"context"
	"slices"
	"strings"
)

// Stations is the published position directory for one facility.
//
// A controller holds it to name another controller's channel, which is a
// published fact rather than a decision: "contact Ground one two one point
// niner" is the chart read aloud, and a frequency invented in its place is a
// pilot calling nobody.
//
// It is not how a call is assigned. Which role answers a transmission is
// routing's explicit assignment, made from the frequency the pilot keyed up on,
// and nothing here may be used to infer it.
type Stations interface {
	At(ctx context.Context, airportID string) ([]StationView, error)
}

// StationsFunc adapts a function, for tests and small compositions.
type StationsFunc func(context.Context, string) ([]StationView, error)

func (f StationsFunc) At(ctx context.Context, airportID string) ([]StationView, error) {
	return f(ctx, airportID)
}

// StationOn is the ID of the position a field publishes for a role on a
// channel, or empty where the channel names nobody there.
func StationOn(ctx context.Context, stations Stations, facility string, role Role, channel FrequencyHz) string {
	if stations == nil || channel == 0 || facility == "" {
		return ""
	}
	published, err := stations.At(ctx, facility)
	if err != nil {
		return ""
	}
	for _, station := range published {
		if station.Role == role && station.FrequencyHz == channel {
			return station.ID
		}
	}
	return ""
}

// PublishesChannel reports whether a facility publishes a channel for a
// position of one of the roles given.
func PublishesChannel(ctx context.Context, stations Stations, facility string, channel FrequencyHz, roles ...Role) bool {
	if stations == nil || channel == 0 || strings.TrimSpace(facility) == "" {
		return false
	}
	published, err := stations.At(ctx, facility)
	if err != nil {
		return false
	}
	for _, position := range published {
		if position.FrequencyHz == channel && slices.Contains(roles, position.Role) {
			return true
		}
	}
	return false
}

// PositionsFor is every position a facility publishes for a role with a channel
// to call it on, in the order it publishes them. Which of several is named to a
// pilot, and whether any is, is the role's.
func PositionsFor(ctx context.Context, stations Stations, facility string, role Role) []StationView {
	if stations == nil || facility == "" {
		return nil
	}
	published, err := stations.At(ctx, facility)
	if err != nil {
		return nil
	}
	var positions []StationView
	for _, station := range published {
		if station.Role == role && station.FrequencyHz != 0 {
			positions = append(positions, station)
		}
	}
	return positions
}
