// Package ttl parses, validates, and formats GPUBuddy session TTL durations.
package ttl

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// MinTTL prevents accidental zero or sub-second sessions.
	MinTTL = time.Second
	// MaxTTL matches Phase 1 runtime AUTO_TTL_SECONDS hard cap (7 days).
	MaxTTL = 7 * 24 * time.Hour
)

var (
	// ErrInvalidTTL is returned when a TTL string cannot be parsed.
	ErrInvalidTTL = errors.New("invalid TTL duration")
	// ErrTTLOutOfRange is returned when a TTL is outside [1s, 7d].
	ErrTTLOutOfRange = errors.New("TTL must be between 1s and 7d (168h)")
)

// Parse parses a human-friendly TTL string (e.g., "2h", "30m", "1h30m", "2d", "45s")
// and validates that it lies within [MinTTL, MaxTTL].
func Parse(raw string) (time.Duration, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, fmt.Errorf("%w: empty value", ErrInvalidTTL)
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("%w: signed durations are not allowed", ErrInvalidTTL)
	}

	var d time.Duration
	if strings.HasSuffix(s, "d") && !strings.ContainsAny(s, "hms") {
		numStr := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("%w: %q", ErrInvalidTTL, raw)
		}
		if days > 7 {
			return 0, fmt.Errorf("%w: got %dd", ErrTTLOutOfRange, days)
		}
		d = time.Duration(days) * 24 * time.Hour
	} else {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("%w: %q (examples: 30m, 2h, 1h30m)", ErrInvalidTTL, raw)
		}
		d = parsed
	}

	if d < MinTTL || d > MaxTTL {
		return 0, fmt.Errorf("%w: got %s", ErrTTLOutOfRange, d)
	}
	return d, nil
}

// Seconds returns the ceiling number of whole seconds for AUTO_TTL_SECONDS.
func Seconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	secs := int64(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	return secs
}

// FormatCountdown formats a remaining duration as HH:MM:SS (clamped at 00:00:00).
func FormatCountdown(d time.Duration) string {
	if d <= 0 {
		return "00:00:00"
	}
	totalSeconds := int64(d / time.Second)
	hours := totalSeconds / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
}
