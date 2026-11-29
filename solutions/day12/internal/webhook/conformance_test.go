package webhook_test

import (
	"testing"

	"example.com/payd/internal/storetest"
	"example.com/payd/internal/webhook"
)

func TestWebhooksConformance(t *testing.T) {
	storetest.Webhooks(t, func(*testing.T) webhook.Store { return webhook.NewMemStore() })
}
