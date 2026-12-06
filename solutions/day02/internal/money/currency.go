package money

import "fmt"

// Currency is an ISO 4217 currency. The zero value is "no currency" and is
// never valid in an Amount produced by this package's constructors.
//
// Currency is a small comparable struct, so it can be compared with == and
// used as a map key, and callers can't forge one with a bad exponent: the
// fields are unexported and the only values come from the variables below.
type Currency struct {
	code     string
	exponent int
}

// The currencies payd supports. Exponent is the number of minor-unit digits.
var (
	JPY = Currency{code: "JPY", exponent: 0}
	INR = Currency{code: "INR", exponent: 2}
	SAR = Currency{code: "SAR", exponent: 2}
	AED = Currency{code: "AED", exponent: 2}
	USD = Currency{code: "USD", exponent: 2}
)

var currencies = map[string]Currency{
	JPY.code: JPY,
	INR.code: INR,
	SAR.code: SAR,
	AED.code: AED,
	USD.code: USD,
}

// LookupCurrency returns the supported currency with the given upper-case
// ISO 4217 code, or an error matching ErrUnknownCurrency.
func LookupCurrency(code string) (Currency, error) {
	c, ok := currencies[code]
	if !ok {
		return Currency{}, fmt.Errorf("%w: %q", ErrUnknownCurrency, code)
	}
	return c, nil
}

// Code returns the three-letter ISO 4217 code, e.g. "USD".
func (c Currency) Code() string { return c.code }

// Exponent returns the number of minor-unit digits: 2 for USD, 0 for JPY.
func (c Currency) Exponent() int { return c.exponent }

// IsZero reports whether c is the zero Currency.
func (c Currency) IsZero() bool { return c == Currency{} }

// String implements fmt.Stringer.
func (c Currency) String() string { return c.code }
