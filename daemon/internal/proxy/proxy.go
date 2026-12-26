// Package proxy serves a lightweight reverse proxy on 127.0.0.1:<proxyPort>
// that forwards Jupyter HTTP/WebSocket traffic to the container while exposing
// a token-protected /gpubuddy/metrics JSON endpoint over the same tunnel.
package proxy

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jashndx/GPUBuddy/daemon/internal/preflight"
)

const (
	metricsRateLimitMax    = 20
	metricsRateLimitWindow = 10 * time.Second
)

type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string][]time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{buckets: make(map[string][]time.Time)}
}

func (rl *rateLimiter) allow(key string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := now.Add(-metricsRateLimitWindow)

	// Periodically prune expired client keys to keep memory bounded on long sessions.
	if len(rl.buckets) > 128 {
		for k, timestamps := range rl.buckets {
			if len(timestamps) == 0 || !timestamps[len(timestamps)-1].After(cutoff) {
				delete(rl.buckets, k)
			}
		}
	}

	prev := rl.buckets[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= metricsRateLimitMax {
		rl.buckets[key] = kept
		return false
	}
	rl.buckets[key] = append(kept, now)
	return true
}

func clientKey(r *http.Request) string {
	if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
		return cfIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

// MetricsFunc retrieves the latest GPU metrics snapshot.
type MetricsFunc func(ctx context.Context) (preflight.GPUMetrics, error)

// Server wraps an HTTP reverse proxy + metrics handler bound to loopback.
type Server struct {
	Port   int
	server *http.Server
}

// NewHandler constructs the HTTP handler routing /gpubuddy/metrics and proxying all else.
func NewHandler(upstream *url.URL, token string, metricsFn MetricsFunc) http.Handler {
	rp := httputil.NewSingleHostReverseProxy(upstream)
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "upstream jupyter server unreachable",
		})
	}

	limiter := newRateLimiter()
	mux := http.NewServeMux()
	mux.HandleFunc("/gpubuddy/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !limiter.allow(clientKey(r), time.Now()) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "rate limit exceeded"})
			return
		}
		if !authorized(r, token) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
			return
		}
		metrics, err := metricsFn(r.Context())
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "gpu metrics unavailable"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(metrics)
	})
	mux.Handle("/", rp)
	return mux
}

// authorized performs constant-time token comparison via ?token= or Authorization: Bearer.
func authorized(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	candidate := r.URL.Query().Get("token")
	if candidate == "" {
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			candidate = strings.TrimSpace(auth[7:])
		}
	}
	if len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// Start binds the proxy on 127.0.0.1:0 and begins serving until Stop is called.
func Start(upstreamPort int, token string, metricsFn MetricsFunc) (*Server, error) {
	upstream, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", upstreamPort))
	if err != nil {
		return nil, fmt.Errorf("parse upstream URL: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on loopback proxy: %w", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, fmt.Errorf("unexpected proxy address type %T", ln.Addr())
	}

	srv := &http.Server{
		Handler:           NewHandler(upstream, token, metricsFn),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	return &Server{
		Port:   addr.Port,
		server: srv,
	}, nil
}

// Stop gracefully shuts down the loopback proxy server.
func (s *Server) Stop(ctx context.Context) error {
	if s == nil || s.server == nil {
		return nil
	}
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.server.Shutdown(shutCtx)
}
