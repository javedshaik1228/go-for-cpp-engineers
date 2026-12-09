package money

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Amount is a quantity of money in integer minor units of one currency.
// The zero value is the zero Amount with no currency; Amount values are
// immutable, so pass and return them by value.
type Amount struct {
	minor    int64
	currency Currency
}

// New returns an Amount of minor units of c: New(1050, USD) is 10.50 USD.
func New(minor int64, c Currency) Amount {
	return Amount{minor: minor, currency: c}
}

// Minor returns the amount in minor units.
func (a Amount) Minor() int64 { return a.minor }

// Currency returns the amount's currency.
func (a Amount) Currency() Currency { return a.currency }

// IsZero reports whether the amount is zero, in any currency.
func (a Amount) IsZero() bool { return a.minor == 0 }

// Add returns a+b. It fails with a *MismatchError if the currencies differ
// and with ErrOverflow if the result doesn't fit in int64.
func (a Amount) Add(b Amount) (Amount, error) {
	if a.currency != b.currency {
		return Amount{}, &MismatchError{Op: "Add", Left: a.currency, Right: b.currency}
	}
	if (b.minor > 0 && a.minor > math.MaxInt64-b.minor) ||
		(b.minor < 0 && a.minor < math.MinInt64-b.minor) {
		return Amount{}, fmt.Errorf("Add %v and %v: %w", a, b, ErrOverflow)
	}
	return Amount{minor: a.minor + b.minor, currency: a.currency}, nil
}

// Sub returns a-b, with the same failure modes as Add.
func (a Amount) Sub(b Amount) (Amount, error) {
	if a.currency != b.currency {
		return Amount{}, &MismatchError{Op: "Sub", Left: a.currency, Right: b.currency}
	}
	if (b.minor < 0 && a.minor > math.MaxInt64+b.minor) ||
		(b.minor > 0 && a.minor < math.MinInt64+b.minor) {
		return Amount{}, fmt.Errorf("Sub %v from %v: %w", b, a, ErrOverflow)
	}
	return Amount{minor: a.minor - b.minor, currency: a.currency}, nil
}

// Neg returns -a. It fails with ErrOverflow for the most negative amount,
// whose negation doesn't fit in int64.
func (a Amount) Neg() (Amount, error) {
	if a.minor == math.MinInt64 {
		return Amount{}, fmt.Errorf("Neg %v: %w", a, ErrOverflow)
	}
	return Amount{minor: -a.minor, currency: a.currency}, nil
}

// String formats the amount as "CODE value", e.g. "USD 10.50", "JPY 10000",
// "USD -0.05". The output is always accepted by Parse.
func (a Amount) String() string {
	// Work in uint64 so that the magnitude of math.MinInt64 is representable.
	neg := a.minor < 0
	mag := uint64(a.minor)
	if neg {
		mag = -mag
	}
	digits := strconv.FormatUint(mag, 10)

	var b strings.Builder
	b.WriteString(a.currency.code)
	b.WriteByte(' ')
	if neg {
		b.WriteByte('-')
	}
	exp := a.currency.exponent
	if exp == 0 {
		b.WriteString(digits)
		return b.String()
	}
	if len(digits) <= exp {
		digits = strings.Repeat("0", exp-len(digits)+1) + digits
	}
	b.WriteString(digits[:len(digits)-exp])
	b.WriteByte('.')
	b.WriteString(digits[len(digits)-exp:])
	return b.String()
}

// Parse reads "CODE value" as produced by String: exactly one space, an
// optional leading '-', digits, and for currencies with a minor unit an
// optional '.' followed by 1..Exponent digits. Every error is a *ParseError
// wrapping ErrSyntax, ErrUnknownCurrency or ErrOverflow.
func Parse(s string) (Amount, error) {
	a, err := parse(s)
	if err != nil {
		return Amount{}, &ParseError{Input: s, Err: err}
	}
	return a, nil
}

func parse(s string) (Amount, error) {
	code, value, ok := strings.Cut(s, " ")
	if !ok || len(code) != 3 {
		return Amount{}, ErrSyntax
	}
	c, err := LookupCurrency(code)
	if err != nil {
		return Amount{}, ErrUnknownCurrency
	}

	neg := strings.HasPrefix(value, "-")
	if neg {
		value = value[1:]
	}
	whole, frac, hasDot := strings.Cut(value, ".")
	if !allDigits(whole) || (hasDot && (c.exponent == 0 || !allDigits(frac) || len(frac) > c.exponent)) {
		return Amount{}, ErrSyntax
	}
	// Pad the fraction to the currency's exponent: "10.5" USD is 1050 cents.
	digits := whole + frac + strings.Repeat("0", c.exponent-len(frac))

	// Parse the magnitude as uint64 so that the most negative int64 parses.
	mag, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return Amount{}, ErrOverflow // only range errors remain: syntax was checked
	}
	switch {
	case !neg && mag > math.MaxInt64:
		return Amount{}, ErrOverflow
	case neg && mag > uint64(math.MaxInt64)+1:
		return Amount{}, ErrOverflow
	}
	minor := int64(mag) // for mag == MaxInt64+1 this is MinInt64, which is what we want
	if neg {
		minor = -minor
	}
	return Amount{minor: minor, currency: c}, nil
}

// allDigits reports whether s is a non-empty run of ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
