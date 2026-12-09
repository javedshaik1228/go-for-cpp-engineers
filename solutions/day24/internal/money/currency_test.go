package money_test

import (
	"errors"
	"testing"

	"example.com/payd/internal/money"
)

func TestLookupCurrency(t *testing.T) {
	tests := []struct {
		code     string
		want     money.Currency
		exponent int
	}{
		{"JPY", money.JPY, 0},
		{"INR", money.INR, 2},
		{"SAR", money.SAR, 2},
		{"AED", money.AED, 2},
		{"USD", money.USD, 2},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got, err := money.LookupCurrency(tt.code)
			if err != nil {
				t.Fatalf("LookupCurrency(%q) error: %v", tt.code, err)
			}
			if got != tt.want {
				t.Errorf("LookupCurrency(%q) = %v, want %v", tt.code, got, tt.want)
			}
			if got.Code() != tt.code {
				t.Errorf("Code() = %q, want %q", got.Code(), tt.code)
			}
			if got.Exponent() != tt.exponent {
				t.Errorf("Exponent() = %d, want %d", got.Exponent(), tt.exponent)
			}
			if got.String() != tt.code {
				t.Errorf("String() = %q, want %q", got.String(), tt.code)
			}
		})
	}
}

func TestLookupCurrencyUnknown(t *testing.T) {
	for _, code := range []string{"", "usd", "EUR", "XXX", "US", "USDD", " USD"} {
		_, err := money.LookupCurrency(code)
		if !errors.Is(err, money.ErrUnknownCurrency) {
			t.Errorf("LookupCurrency(%q) error = %v, want ErrUnknownCurrency", code, err)
		}
	}
}

func TestCurrencyZeroValue(t *testing.T) {
	var c money.Currency
	if !c.IsZero() {
		t.Error("zero Currency should report IsZero")
	}
	if money.USD.IsZero() {
		t.Error("USD should not report IsZero")
	}
	// Currencies are comparable values, so they work as map keys.
	balances := map[money.Currency]int64{money.USD: 1, money.JPY: 2}
	if balances[money.USD] != 1 || balances[money.JPY] != 2 {
		t.Error("Currency must be usable as a map key")
	}
}
