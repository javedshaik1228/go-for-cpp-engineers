package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderEventID    = "Payd-Event-Id"
	HeaderSignature  = "Payd-Signature"
	DefaultTolerance = 5 * time.Minute
)

var (
	ErrInvalidSignature = errors.New("webhook: invalid signature")
	ErrExpiredSignature = errors.New("webhook: expired signature")
)

// Sign produces a Payd-Signature header value ("t=<unix>,v1=<hex>") using
// HMAC-SHA256 over "<unix>.<raw payload>".
func Sign(secret, payload []byte, ts time.Time) string {
	t := strconv.FormatInt(ts.Unix(), 10)
	mac := computeMAC(secret, t, payload)
	return fmt.Sprintf("t=%s,v1=%s", t, hex.EncodeToString(mac))
}

// Verify checks header against secret, payload, now, and tolerance in constant
// time. A zero tolerance uses DefaultTolerance (5 minutes).
func Verify(header string, secret, payload []byte, now time.Time, tolerance time.Duration) error {
	if tolerance <= 0 {
		tolerance = DefaultTolerance
	}
	var tsStr string
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			tsStr = v
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil {
				return ErrInvalidSignature
			}
			sigs = append(sigs, b)
		}
	}
	if tsStr == "" || len(sigs) == 0 {
		return ErrInvalidSignature
	}
	unixTS, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrInvalidSignature
	}
	skew := now.Sub(time.Unix(unixTS, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > tolerance {
		return ErrExpiredSignature
	}
	expected := computeMAC(secret, tsStr, payload)
	for _, got := range sigs {
		if hmac.Equal(got, expected) {
			return nil
		}
	}
	return ErrInvalidSignature
}

func computeMAC(secret []byte, unixStr string, payload []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(unixStr))
	_, _ = mac.Write([]byte{'.'})
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}
