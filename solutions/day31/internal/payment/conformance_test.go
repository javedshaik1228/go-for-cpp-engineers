package payment_test

import (
	"testing"

	"example.com/payd/internal/payment"
	"example.com/payd/internal/storetest"
)

// The same contract pgstore.Payments runs against Postgres.
func TestMemRepositoryConformance(t *testing.T) {
	storetest.Payments(t, func(*testing.T) payment.Repository { return payment.NewMemRepository() })
}
