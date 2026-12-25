package preflight

import (
	"testing"
	"time"
)

func TestParseMetricsCSV(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	m, err := ParseMetricsCSV("NVIDIA GeForce RTX 4060, 42, 2048, 8192", "0", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Name != "NVIDIA GeForce RTX 4060" {
		t.Fatalf("unexpected name: %q", m.Name)
	}
	if m.UtilizationPct != 42 || m.MemoryUsedMB != 2048 || m.MemoryTotalMB != 8192 {
		t.Fatalf("unexpected metrics: %+v", m)
	}
	if m.MemoryUsedPct != 25.0 {
		t.Fatalf("expected 25.0%% memory usage, got %v", m.MemoryUsedPct)
	}
}

func TestParseMetricsCSVInvalid(t *testing.T) {
	if _, err := ParseMetricsCSV("bad line", "0", time.Now()); err == nil {
		t.Fatal("expected error for malformed CSV")
	}
}
