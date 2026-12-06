package main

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

const tolerance = 5 * time.Minute

// Sign returns "t=<unix>,v1=<hex HMAC-SHA256(secret, "t.body")>".
func Sign(secret, body []byte, now time.Time) string {
	t := strconv.FormatInt(now.Unix(), 10)
	return "t=" + t + ",v1=" + mac(secret, t, body)
}

func mac(secret []byte, t string, body []byte) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(t + "."))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func Verify(secret, body []byte, header string, now time.Time) error {
	var t, v1 string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "t":
			t = v
		case "v1":
			v1 = v
		}
	}
	ts, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return errors.New("bad timestamp")
	}
	if d := now.Sub(time.Unix(ts, 0)).Abs(); d > tolerance {
		return fmt.Errorf("timestamp outside tolerance (%v old)", d)
	}
	// hmac.Equal compares in constant time: no early exit to time.
	if !hmac.Equal([]byte(v1), []byte(mac(secret, t, body))) {
		return errors.New("signature mismatch")
	}
	return nil
}

func main() {
	secret := []byte("whsec_demo")
	body := []byte(`{"type":"payment.captured","id":"pay_42"}`)
	now := time.Unix(1764581400, 0)
	sig := Sign(secret, body, now)
	fmt.Println("Payd-Signature:", sig)

	fmt.Println("valid:     ", Verify(secret, body, sig, now.Add(time.Minute)))
	fmt.Println("tampered:  ", Verify(secret, []byte(`{"type":"payment.refunded"}`), sig, now))
	fmt.Println("replayed:  ", Verify(secret, body, sig, now.Add(time.Hour)))
	fmt.Println("wrong key: ", Verify([]byte("guess"), body, sig, now))
}
