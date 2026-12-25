package joincode

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func validPayload() Payload {
	return Payload{
		URL:       "https://bright-fox-1234.trycloudflare.com",
		Token:     strings.Repeat("a", 64),
		GPU:       "RTX 4060",
		ExpiresAt: time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	in := validPayload()
	code, err := Encode(in)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	if !strings.HasPrefix(code, Prefix) {
		t.Fatalf("expected prefix %q, got %q", Prefix, code)
	}
	if strings.ContainsAny(code, "+/= \n") {
		t.Fatalf("join code is not URL-safe: %q", code)
	}

	out, err := Decode("  " + code + "\n")
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if out != in {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", out, in)
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	badPrefix := "BAD-" + base64.RawURLEncoding.EncodeToString([]byte(`{}`))
	cases := []struct {
		name    string
		input   string
		wantErr error
	}{
		{"empty", "", ErrInvalidPrefix},
		{"wrong prefix", badPrefix, ErrInvalidPrefix},
		{"empty payload", Prefix, ErrInvalidEncoding},
		{"invalid base64", Prefix + "!!!notbase64!!!", ErrInvalidEncoding},
		{"invalid json", Prefix + base64.RawURLEncoding.EncodeToString([]byte("{not-json")), ErrInvalidPayload},
		{"missing url", Prefix + base64.RawURLEncoding.EncodeToString([]byte(`{"token":"` + strings.Repeat("a", 32) + `","gpu":"RTX","expiresAt":"2030-01-01T00:00:00Z"}`)), ErrInvalidPayload},
		{"insecure non-local http", Prefix + base64.RawURLEncoding.EncodeToString([]byte(`{"url":"http://example.com","token":"` + strings.Repeat("a", 32) + `","gpu":"RTX","expiresAt":"2030-01-01T00:00:00Z"}`)), ErrInvalidPayload},
		{"short token", Prefix + base64.RawURLEncoding.EncodeToString([]byte(`{"url":"https://a.trycloudflare.com","token":"short","gpu":"RTX","expiresAt":"2030-01-01T00:00:00Z"}`)), ErrInvalidPayload},
		{"control char token", Prefix + base64.RawURLEncoding.EncodeToString([]byte(`{"url":"https://a.trycloudflare.com","token":"` + strings.Repeat("a", 20) + `\u001f` + strings.Repeat("b", 20) + `","gpu":"RTX","expiresAt":"2030-01-01T00:00:00Z"}`)), ErrInvalidPayload},
		{"bad expiresAt", Prefix + base64.RawURLEncoding.EncodeToString([]byte(`{"url":"https://a.trycloudflare.com","token":"` + strings.Repeat("a", 32) + `","gpu":"RTX","expiresAt":"not-a-date"}`)), ErrInvalidPayload},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.input)
			if err == nil {
				t.Fatalf("expected error %v, got nil", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestAllowLocalhostHTTP(t *testing.T) {
	p := validPayload()
	p.URL = "http://127.0.0.1:18888"
	if _, err := Encode(p); err != nil {
		t.Fatalf("expected localhost http to be allowed for --no-tunnel testing: %v", err)
	}
}

func TestIsExpired(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := validPayload()
	p.ExpiresAt = now.Add(time.Minute).Format(time.RFC3339)
	exp, err := p.IsExpired(now)
	if err != nil || exp {
		t.Fatalf("expected not expired, got exp=%v err=%v", exp, err)
	}

	p.ExpiresAt = now.Format(time.RFC3339)
	exp, err = p.IsExpired(now)
	if err != nil || !exp {
		t.Fatalf("expected expired at exact boundary, got exp=%v err=%v", exp, err)
	}
}

func TestGenerateTokenAndSessionID(t *testing.T) {
	t1, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken error: %v", err)
	}
	t2, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken error: %v", err)
	}
	if len(t1) != 64 || len(t2) != 64 {
		t.Fatalf("expected 64-char hex token (256-bit), got %d and %d", len(t1), len(t2))
	}
	if t1 == t2 {
		t.Fatal("expected unique random tokens")
	}

	id, err := GenerateSessionID()
	if err != nil || len(id) != 12 {
		t.Fatalf("expected 12-char session ID, got %q (err=%v)", id, err)
	}
}
