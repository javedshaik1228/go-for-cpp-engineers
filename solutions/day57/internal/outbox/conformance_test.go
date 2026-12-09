package outbox_test

import (
	"testing"

	"example.com/payd/internal/outbox"
	"example.com/payd/internal/storetest"
)

func TestOutboxConformance(t *testing.T) {
	storetest.Outbox(t, func(*testing.T) outbox.Store { return outbox.NewMemStore() })
}
