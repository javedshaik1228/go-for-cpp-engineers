package payment_test

import (
	"errors"
	"math"
	"testing"

	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
)

func TestFee(t *testing.T) {
	tests := []struct {
		amount money.Amount
		bps    int64
		want   int64
	}{
		{jpy(10000), 300, 300},
		{jpy(1), 300, 0},
		{jpy(17), 300, 1}, // 0.51 rounds up
		{jpy(16), 300, 0}, // 0.48 rounds down
		{jpy(5000), 0, 0},
		{jpy(5000), 10000, 5000},
		{money.New(math.MaxInt64, money.USD), 10000, math.MaxInt64}, // no intermediate overflow
		{money.New(math.MaxInt64, money.USD), 300, 276701161105643274},
	}
	for _, tt := range tests {
		got, err := payment.Fee(tt.amount, tt.bps)
		if err != nil || got.Minor() != tt.want || got.Currency() != tt.amount.Currency() {
			t.Errorf("Fee(%v, %d) = %v, %v; want %d", tt.amount, tt.bps, got, err, tt.want)
		}
	}
	for _, bps := range []int64{-1, 10001} {
		if _, err := payment.Fee(jpy(100), bps); !errors.Is(err, payment.ErrInvalidAmount) {
			t.Errorf("Fee with %d bps: error = %v", bps, err)
		}
	}
}

func TestAccountNames(t *testing.T) {
	if got := payment.PayableAccount("m42", money.JPY); got != "merchant:m42:payable:JPY" {
		t.Errorf("PayableAccount = %q", got)
	}
	if got := payment.ReceivableAccount("a1", money.USD); got != "acquirer:a1:receivable:USD" {
		t.Errorf("ReceivableAccount = %q", got)
	}
	if got := payment.FeesAccount(money.INR); got != "revenue:fees:INR" {
		t.Errorf("FeesAccount = %q", got)
	}
}
