package money_test

import (
	"errors"
	"math"
	"testing"

	"example.com/payd/internal/money"
)

func TestAmountZeroValue(t *testing.T) {
	var a money.Amount
	if !a.IsZero() {
		t.Error("zero Amount should report IsZero")
	}
	if !a.Currency().IsZero() {
		t.Error("zero Amount should have the zero Currency")
	}
	if money.New(0, money.USD).IsZero() != true {
		t.Error("New(0, USD) should report IsZero")
	}
	if money.New(1, money.USD).IsZero() {
		t.Error("New(1, USD) should not report IsZero")
	}
}

func TestAmountAccessors(t *testing.T) {
	a := money.New(1050, money.USD)
	if a.Minor() != 1050 {
		t.Errorf("Minor() = %d, want 1050", a.Minor())
	}
	if a.Currency() != money.USD {
		t.Errorf("Currency() = %v, want USD", a.Currency())
	}
}

func TestAmountString(t *testing.T) {
	tests := []struct {
		in   money.Amount
		want string
	}{
		{money.New(10000, money.JPY), "JPY 10000"},
		{money.New(-5, money.JPY), "JPY -5"},
		{money.New(1050, money.USD), "USD 10.50"},
		{money.New(5, money.USD), "USD 0.05"},
		{money.New(-5, money.USD), "USD -0.05"},
		{money.New(-1999, money.INR), "INR -19.99"},
		{money.New(0, money.AED), "AED 0.00"},
		{money.New(math.MaxInt64, money.SAR), "SAR 92233720368547758.07"},
		{money.New(math.MinInt64, money.SAR), "SAR -92233720368547758.08"},
	}
	for _, tt := range tests {
		if got := tt.in.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestAdd(t *testing.T) {
	tests := []struct {
		name string
		a, b money.Amount
		want money.Amount
	}{
		{"simple", money.New(100, money.USD), money.New(250, money.USD), money.New(350, money.USD)},
		{"negative", money.New(100, money.USD), money.New(-250, money.USD), money.New(-150, money.USD)},
		{"zero", money.New(0, money.JPY), money.New(7, money.JPY), money.New(7, money.JPY)},
		{"to max", money.New(math.MaxInt64-1, money.INR), money.New(1, money.INR), money.New(math.MaxInt64, money.INR)},
		{"to min", money.New(math.MinInt64+1, money.INR), money.New(-1, money.INR), money.New(math.MinInt64, money.INR)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.a.Add(tt.b)
			if err != nil {
				t.Fatalf("Add error: %v", err)
			}
			if got != tt.want {
				t.Errorf("Add = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSub(t *testing.T) {
	tests := []struct {
		name string
		a, b money.Amount
		want money.Amount
	}{
		{"simple", money.New(350, money.USD), money.New(100, money.USD), money.New(250, money.USD)},
		{"below zero", money.New(100, money.USD), money.New(250, money.USD), money.New(-150, money.USD)},
		{"minus negative", money.New(1, money.JPY), money.New(-1, money.JPY), money.New(2, money.JPY)},
		{"to min", money.New(math.MinInt64+1, money.AED), money.New(1, money.AED), money.New(math.MinInt64, money.AED)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.a.Sub(tt.b)
			if err != nil {
				t.Fatalf("Sub error: %v", err)
			}
			if got != tt.want {
				t.Errorf("Sub = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOverflow(t *testing.T) {
	maxUSD := money.New(math.MaxInt64, money.USD)
	minUSD := money.New(math.MinInt64, money.USD)
	one := money.New(1, money.USD)
	minusOne := money.New(-1, money.USD)

	cases := []struct {
		name string
		op   func() (money.Amount, error)
	}{
		{"max + 1", func() (money.Amount, error) { return maxUSD.Add(one) }},
		{"min + -1", func() (money.Amount, error) { return minUSD.Add(minusOne) }},
		{"min - 1", func() (money.Amount, error) { return minUSD.Sub(one) }},
		{"max - -1", func() (money.Amount, error) { return maxUSD.Sub(minusOne) }},
		{"0 - min", func() (money.Amount, error) { return money.New(0, money.USD).Sub(minUSD) }},
		{"neg min", func() (money.Amount, error) { return minUSD.Neg() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.op()
			if !errors.Is(err, money.ErrOverflow) {
				t.Fatalf("error = %v, want ErrOverflow", err)
			}
			if !got.IsZero() {
				t.Errorf("on error the result must be the zero Amount, got %v", got)
			}
		})
	}
}

func TestNeg(t *testing.T) {
	got, err := money.New(1050, money.USD).Neg()
	if err != nil {
		t.Fatalf("Neg error: %v", err)
	}
	if want := money.New(-1050, money.USD); got != want {
		t.Errorf("Neg = %v, want %v", got, want)
	}
}

func TestCurrencyMismatch(t *testing.T) {
	usd := money.New(100, money.USD)
	jpy := money.New(100, money.JPY)

	for name, op := range map[string]func() (money.Amount, error){
		"Add": func() (money.Amount, error) { return usd.Add(jpy) },
		"Sub": func() (money.Amount, error) { return usd.Sub(jpy) },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := op()
			if err == nil {
				t.Fatal("expected an error")
			}
			if !got.IsZero() {
				t.Errorf("on error the result must be the zero Amount, got %v", got)
			}
			// The typed error carries the details; errors.AsType is new in Go 1.26.
			mm, ok := errors.AsType[*money.MismatchError](err)
			if !ok {
				t.Fatalf("error %v (%T) is not a *money.MismatchError", err, err)
			}
			if mm.Op != name || mm.Left != money.USD || mm.Right != money.JPY {
				t.Errorf("MismatchError = %+v, want Op=%s Left=USD Right=JPY", *mm, name)
			}
			// It also matches the sentinel, so callers that only care about
			// the category can use errors.Is.
			if !errors.Is(err, money.ErrCurrencyMismatch) {
				t.Errorf("errors.Is(err, ErrCurrencyMismatch) = false for %v", err)
			}
		})
	}
}
