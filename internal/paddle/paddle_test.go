package paddle

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

func sign(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + ":"))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	secret := "pdl_ntfset_test"
	body := []byte(`{"event_id":"evt_1"}`)
	now := time.Unix(1700000000, 0)
	ts := fmt.Sprint(now.Unix())
	good := "ts=" + ts + ";h1=" + sign(secret, ts, body)

	if err := VerifySignature(good, body, secret, now, 5*time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// ротация секрета: один из нескольких h1 подходит
	rotated := "ts=" + ts + ";h1=deadbeef;h1=" + sign(secret, ts, body)
	if err := VerifySignature(rotated, body, secret, now, 5*time.Minute); err != nil {
		t.Fatalf("rotated signature rejected: %v", err)
	}

	cases := map[string]struct {
		header string
		body   []byte
		secret string
		now    time.Time
	}{
		"tampered body": {good, []byte(`{"event_id":"evt_2"}`), secret, now},
		"wrong secret":  {good, body, "other", now},
		"too old":       {good, body, secret, now.Add(10 * time.Minute)},
		"empty secret":  {"ts=" + ts + ";h1=" + sign("", ts, body), body, "", now},
		"garbage":       {"nonsense", body, secret, now},
	}
	for name, c := range cases {
		if err := VerifySignature(c.header, c.body, c.secret, c.now, 5*time.Minute); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
