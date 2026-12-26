package tower

import "github.com/x-z7a/zoal-atc-console/internal/atc/contract"

// What Tower's transmissions instruct, as data (contract/uplink.go). Each is
// built from the same record as the words.

// elements is a runway clearance: the takeoff with the heading it assigned,
// the landing (an option or a touch-and-go is still a clearance onto the
// runway), or line up and wait.
func (c *Clearance) elements() []contract.Element {
	switch c.Kind {
	case ClearanceTakeoff:
		out := []contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, c.Runway)}
		if c.Initial.HeadingDeg > 0 {
			turn := contract.TurnEither
			if c.Initial.Right {
				turn = contract.TurnRight
			}
			out = append(out, contract.FlyHeading(c.Initial.HeadingDeg, turn))
		}
		return out
	case ClearanceLanding, ClearanceOption, ClearanceTouchAndGo:
		return []contract.Element{contract.OnRunway(contract.ElementClearedLand, c.Runway)}
	case ClearanceLineUp:
		return []contract.Element{contract.OnRunway(contract.ElementLineUpAndWait, c.Runway)}
	}
	return nil
}

// elements is a crossing, and the runway beyond it to stop before.
func (c *Crossing) elements() []contract.Element {
	out := []contract.Element{contract.OnRunway(contract.ElementCrossRunway, c.Runway)}
	if c.HoldShort != "" {
		out = append(out, contract.OnRunway(contract.ElementHoldShort, c.HoldShort))
	}
	return out
}

// handoffElements is the contact a hand-on said, from the record of it.
func (s *State) handoffElements() []contract.Element {
	return contract.ContactElements(s.HandedTo, s.HandedToHz, 0)
}

func holdShort(runway string) []contract.Element {
	return []contract.Element{contract.OnRunway(contract.ElementHoldShort, runway)}
}

// stopShort is an aircraft cleared onto or across a runway and stopped again. "Hold
// position" is what stops one already released from its hold line.
func stopShort(runway string) []contract.Element {
	return append([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, holdShort(runway)...)
}

func goAround() []contract.Element {
	return []contract.Element{contract.Actionless(contract.ElementGoAround)}
}
