// Package joincode encodes, decodes, and validates GPUBuddy Join Codes
// (format: GPUB-<base64url(json)>).
package joincode

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	// Prefix identifies a GPUBuddy Join Code.
	Prefix = "GPUB-"

	// TokenBytes is the entropy size for generated session tokens (256-bit).
	TokenBytes = 32

	// MinTokenLength matches Phase 1 runtime policy (32 chars minimum).
	MinTokenLength = 32
)

var (
	// ErrInvalidPrefix is returned when a code does not start with GPUB-.
	ErrInvalidPrefix = errors.New("join code must start with GPUB-")
	// ErrInvalidEncoding is returned when the base64url payload cannot be decoded.
	ErrInvalidEncoding = errors.New("join code payload is not valid base64url")
	// ErrInvalidPayload is returned when the JSON payload is malformed or missing fields.
	ErrInvalidPayload = errors.New("join code payload is invalid")
)

// Payload represents the JSON body encoded inside a GPUBuddy Join Code.
type Payload struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	GPU       string `json:"gpu"`
	ExpiresAt string `json:"expiresAt"`
}

// GenerateToken returns a cryptographically random 256-bit hex token (64 chars).
func GenerateToken() (string, error) {
	buf := make([]byte, TokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// GenerateSessionID returns a short, URL-safe random session identifier (12 hex chars).
func GenerateSessionID() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Validate checks required fields, URL scheme, token policy, and RFC3339 expiresAt.
func (p Payload) Validate() error {
	rawURL := strings.TrimSpace(p.URL)
	if rawURL == "" {
		return fmt.Errorf("%w: url is required", ErrInvalidPayload)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%w: url is malformed", ErrInvalidPayload)
	}
	switch parsed.Scheme {
	case "https":
		// Always allowed.
	case "http":
		host := parsed.Hostname()
		if host != "127.0.0.1" && host != "localhost" {
			return fmt.Errorf("%w: non-local url must use https", ErrInvalidPayload)
		}
	default:
		return fmt.Errorf("%w: url scheme must be https (or http for localhost)", ErrInvalidPayload)
	}

	if len(p.Token) < MinTokenLength {
		return fmt.Errorf("%w: token must be at least %d characters", ErrInvalidPayload, MinTokenLength)
	}
	for _, r := range p.Token {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("%w: token must not contain whitespace or control characters", ErrInvalidPayload)
		}
	}
	if strings.TrimSpace(p.GPU) == "" {
		return fmt.Errorf("%w: gpu is required", ErrInvalidPayload)
	}
	if _, err := time.Parse(time.RFC3339, p.ExpiresAt); err != nil {
		return fmt.Errorf("%w: expiresAt must be RFC3339 timestamp", ErrInvalidPayload)
	}
	return nil
}

// ExpiresAtTime parses the ExpiresAt RFC3339 timestamp.
func (p Payload) ExpiresAtTime() (time.Time, error) {
	return time.Parse(time.RFC3339, p.ExpiresAt)
}

// IsExpired reports whether the payload has expired relative to now.
func (p Payload) IsExpired(now time.Time) (bool, error) {
	exp, err := p.ExpiresAtTime()
	if err != nil {
		return true, err
	}
	return !now.Before(exp), nil
}

// Encode validates and serializes a Payload into a compact URL-safe GPUB-<base64url> string.
func Encode(p Payload) (string, error) {
	p.URL = strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if err := p.Validate(); err != nil {
		return "", err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("marshal join code payload: %w", err)
	}
	return Prefix + base64.RawURLEncoding.EncodeToString(data), nil
}

// Decode parses and validates a GPUB-<base64url> Join Code.
func Decode(code string) (Payload, error) {
	trimmed := strings.TrimSpace(code)
	if !strings.HasPrefix(trimmed, Prefix) {
		return Payload{}, ErrInvalidPrefix
	}
	encoded := strings.TrimPrefix(trimmed, Prefix)
	if encoded == "" {
		return Payload{}, ErrInvalidEncoding
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidEncoding, err)
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Payload{}, fmt.Errorf("%w: invalid JSON", ErrInvalidPayload)
	}
	p.URL = strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	return p, nil
}
