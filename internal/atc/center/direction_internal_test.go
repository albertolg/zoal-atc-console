package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A true course of 005 out of Ottawa, where the variation is thirteen degrees
// west, is a magnetic course of 018: eastbound, and an odd level is right.
func TestTheDirectionOfFlightIsDecidedOnMagneticCourse(t *testing.T) {
	magnetic := flightCourse{deg: 18, magnetic: true}
	assert.False(t, wrongDirection(37000, magnetic))
	assert.True(t, wrongDirection(38000, magnetic))
}

// Without a variation the same true course is too close to north to tell.
func TestATrueCourseNearNorthDecidesNothing(t *testing.T) {
	assert.False(t, wrongDirection(38000, flightCourse{deg: 5}))
	assert.False(t, wrongDirection(37000, flightCourse{deg: 5}))
	assert.True(t, wrongDirection(38000, flightCourse{deg: 90}))
}
