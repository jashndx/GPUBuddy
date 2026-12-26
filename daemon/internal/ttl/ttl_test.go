package ttl

import (
	"errors"
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"1s", time.Second},
		{"45s", 45 * time.Second},
		{"30m", 30 * time.Minute},
		{"2h", 2 * time.Hour},
		{" 1h30m ", 90 * time.Minute},
		{"1d", 24 * time.Hour},
		{"7d", 7 * 24 * time.Hour},
		{"168h", 7 * 24 * time.Hour},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := Parse(tc.in)
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("Parse(%q) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []struct {
		in      string
		wantErr error
	}{
		{"", ErrInvalidTTL},
		{"   ", ErrInvalidTTL},
		{"-2h", ErrInvalidTTL},
		{"+2h", ErrInvalidTTL},
		{"abc", ErrInvalidTTL},
		{"0s", ErrTTLOutOfRange},
		{"500ms", ErrTTLOutOfRange},
		{"8d", ErrTTLOutOfRange},
		{"169h", ErrTTLOutOfRange},
		{"0d", ErrInvalidTTL},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			_, err := Parse(tc.in)
			if err == nil {
				t.Fatalf("Parse(%q) expected error %v, got nil", tc.in, tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Parse(%q) expected error %v, got %v", tc.in, tc.wantErr, err)
			}
		})
	}
}

func TestSecondsAndCountdown(t *testing.T) {
	if s := Seconds(1500 * time.Millisecond); s != 2 {
		t.Fatalf("expected ceiling 2s, got %d", s)
	}
	if s := Seconds(2 * time.Hour); s != 7200 {
		t.Fatalf("expected 7200, got %d", s)
	}
	if c := FormatCountdown(2*time.Hour + 3*time.Minute + 4*time.Second); c != "02:03:04" {
		t.Fatalf("unexpected countdown: %s", c)
	}
	if c := FormatCountdown(-5 * time.Second); c != "00:00:00" {
		t.Fatalf("expected clamped countdown 00:00:00, got %s", c)
	}
}
