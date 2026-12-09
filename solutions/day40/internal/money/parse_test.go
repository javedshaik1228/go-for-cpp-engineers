package money_test

import (
	"errors"
	"testing"

	"example.com/payd/internal/money"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want money.Amount
	}{
		{"JPY 10000", money.New(10000, money.JPY)},
		{"JPY 0", money.New(0, money.JPY)},
		{"JPY -5", money.New(-5, money.JPY)},
		{"USD 10.50", money.New(1050, money.USD)},
		{"USD 10.5", money.New(1050, money.USD)},
		{"USD 10", money.New(1000, money.USD)},
		{"USD 0.05", money.New(5, money.USD)},
		{"USD -0.05", money.New(-5, money.USD)},
		{"INR 1234567.89", money.New(123456789, money.INR)},
		{"SAR 92233720368547758.07", money.New(9223372036854775807, money.SAR)},
		{"SAR -92233720368547758.08", money.New(-9223372036854775808, money.SAR)},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := money.Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("Parse(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		in   string
		want error // sentinel the error must match via errors.Is
	}{
		{"", money.ErrSyntax},
		{"USD", money.ErrSyntax},
		{"USD10.50", money.ErrSyntax},
		{"USD  10.50", money.ErrSyntax},
		{" USD 10.50", money.ErrSyntax},
		{"USD 10.50 ", money.ErrSyntax},
		{"USD +10.50", money.ErrSyntax},
		{"USD 1e3", money.ErrSyntax},
		{"USD 1,000.00", money.ErrSyntax},
		{"USD .50", money.ErrSyntax},
		{"USD 10.", money.ErrSyntax},
		{"USD -", money.ErrSyntax},
		{"USD --1", money.ErrSyntax},
		{"USD 10.505", money.ErrSyntax}, // more decimals than USD has
		{"JPY 100.5", money.ErrSyntax},  // JPY has no minor unit
		{"usd 10.50", money.ErrUnknownCurrency},
		{"EUR 10.50", money.ErrUnknownCurrency},
		{"SAR 92233720368547758.08", money.ErrOverflow},
		{"JPY 99999999999999999999", money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := money.Parse(tt.in)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Parse(%q) error = %v, want %v", tt.in, err, tt.want)
			}
			if !got.IsZero() {
				t.Errorf("on error Parse must return the zero Amount, got %v", got)
			}
			// Every parse failure is wrapped in a *ParseError that records the input.
			pe, ok := errors.AsType[*money.ParseError](err)
			if !ok {
				t.Fatalf("error %v (%T) is not a *money.ParseError", err, err)
			}
			if pe.Input != tt.in {
				t.Errorf("ParseError.Input = %q, want %q", pe.Input, tt.in)
			}
		})
	}
}

// FuzzParse checks two properties for any input: Parse never panics, and
// anything Parse accepts survives a String/Parse round trip unchanged.
//
//	go test -fuzz=FuzzParse -fuzztime=30s ./internal/money
func FuzzParse(f *testing.F) {
	for _, seed := range []string{"JPY 10000", "USD 10.50", "USD -0.05", "INR 1234567.89", "SAR 92233720368547758.07", "USD 10.", "EUR 1"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		a, err := money.Parse(s)
		if err != nil {
			return
		}
		b, err := money.Parse(a.String())
		if err != nil {
			t.Fatalf("Parse(%q) ok as %v, but Parse(String()) failed: %v", s, a, err)
		}
		if a != b {
			t.Fatalf("round trip changed the value: %q -> %v -> %q -> %v", s, a, a.String(), b)
		}
	})
}
