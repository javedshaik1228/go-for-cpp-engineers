package webhook_test

import (
	"testing"
	"time"

	"example.com/payd/internal/storetest"
	"example.com/payd/internal/webhook"
)

func TestWebhooksConformance(t *testing.T) {
	storetest.Webhooks(t, func(*testing.T) webhook.Store { return webhook.NewMemStore() })
}

func TestWebhooksDispatchConformance(t *testing.T) {
	storetest.WebhooksDispatch(t, func(_ *testing.T, now func() time.Time) webhook.Store {
		return webhook.NewMemStore(now)
	})
}
