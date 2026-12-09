package idempotency_test

import (
	"testing"

	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/storetest"
)

func TestMemStoreConformance(t *testing.T) {
	storetest.Idempotency(t, func(_ *testing.T, cfg idempotency.Config) idempotency.Store {
		return idempotency.NewMemStore(cfg)
	})
}

func TestFingerprintSeparatesFields(t *testing.T) {
	a := idempotency.Fingerprint("POST", "/v1/payments", []byte(`{"amount":100}`))
	b := idempotency.Fingerprint("POST", "/v1/payments", []byte(`{"amount":200}`))
	c := idempotency.Fingerprint("POST", "/v1/payouts", []byte(`{"amount":100}`))
	d := idempotency.Fingerprint("GET", "/v1/payments", []byte(`{"amount":100}`))
	if a == b || a == c || a == d {
		t.Error("distinct requests produced identical fingerprints")
	}
	if a != idempotency.Fingerprint("POST", "/v1/payments", []byte(`{"amount":100}`)) {
		t.Error("Fingerprint must be deterministic")
	}
}
