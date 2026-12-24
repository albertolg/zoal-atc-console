package contract

import "context"

// WakeCategory is an aircraft type's wake turbulence category as ICAO Doc 8643
// publishes it: L light, M medium, H heavy, J super. FAA JO 7110.65 calls the
// same four small, large, heavy and super.
type WakeCategory string

const (
	WakeLight  WakeCategory = "L"
	WakeMedium WakeCategory = "M"
	WakeHeavy  WakeCategory = "H"
	WakeSuper  WakeCategory = "J"
)

// WakeCategories answers a type designator's wake turbulence category.
//
// It is a published fact about an aircraft type rather than about a flight,
// and no controller holds it: a tower deciding whether the departure behind a
// heavy may go needs both categories, and the type on a track is all the
// surveillance picture says.
type WakeCategories interface {
	WakeCategory(ctx context.Context, designator string) (WakeCategory, bool)
}

// WakeCategoriesFunc adapts a function, for tests and small compositions.
type WakeCategoriesFunc func(ctx context.Context, designator string) (WakeCategory, bool)

func (f WakeCategoriesFunc) WakeCategory(ctx context.Context, designator string) (WakeCategory, bool) {
	return f(ctx, designator)
}
