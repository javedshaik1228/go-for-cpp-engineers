package ledger_test

import (
	"testing"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/storetest"
)

// The same contract pgstore.Ledger runs against Postgres.
func TestMemStoreConformance(t *testing.T) {
	storetest.Ledger(t, func(*testing.T) ledger.Store { return ledger.NewMemStore() })
}
