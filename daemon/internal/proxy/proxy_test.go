package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jashndx/GPUBuddy/daemon/internal/preflight"
)

func TestProxyMetricsAuthAndUpstream(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("jupyter-ok:" + r.URL.Path))
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)

	handler := NewHandler(upURL, token, func(ctx context.Context) (preflight.GPUMetrics, error) {
		return preflight.GPUMetrics{Name: "RTX 4060", UtilizationPct: 33, MemoryUsedMB: 1024, MemoryTotalMB: 8192}, nil
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	// 1. Missing token -> 401
	resp, err := http.Get(ts.URL + "/gpubuddy/metrics")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Wrong token -> 401
	resp, err = http.Get(ts.URL + "/gpubuddy/metrics?token=wrong")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with bad token, got %d", resp.StatusCode)
	}

	// 3. Valid Bearer token -> 200 JSON
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/gpubuddy/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", resp.StatusCode)
	}
	var m preflight.GPUMetrics
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("decode metrics failed: %v", err)
	}
	if m.Name != "RTX 4060" || m.UtilizationPct != 33 {
		t.Fatalf("unexpected metrics payload: %+v", m)
	}

	// 4. Other paths proxied to upstream
	resp, err = http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from upstream proxy, got %d", resp.StatusCode)
	}

	// 5. Rate limiting kicks in on burst probes to /gpubuddy/metrics
	saw429 := false
	for i := 0; i < metricsRateLimitMax+5; i++ {
		r, err := http.Get(ts.URL + "/gpubuddy/metrics?token=wrong")
		if err != nil {
			t.Fatalf("rate limit request %d failed: %v", i, err)
		}
		_ = r.Body.Close()
		if r.StatusCode == http.StatusTooManyRequests {
			saw429 = true
			break
		}
	}
	if !saw429 {
		t.Fatalf("expected HTTP 429 rate limit after burst exceeding %d requests", metricsRateLimitMax)
	}
}
