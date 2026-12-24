package contract

import "strconv"

// SaidThousands is a number walked into its thousands and hundreds, each said
// with the seat's own words: 2500 is "two thousand five hundred". The thousands
// are handed over already said (Thousands), and the hundreds as a count from
// one to nine. A number with neither is said digit by digit.
func SaidThousands(value int, thousands func(count Words) Words, hundreds func(count int) Words) Words {
	var parts []Words
	if count := value / 1000; count > 0 {
		parts = append(parts, thousands(Thousands(count)))
	}
	if count := value % 1000 / 100; count > 0 {
		parts = append(parts, hundreds(count))
	}
	if len(parts) == 0 {
		return SaidDigits(strconv.Itoa(value))
	}
	return Joined(" ", parts...)
}
