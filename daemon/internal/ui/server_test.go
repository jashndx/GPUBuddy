package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUIAuthAndValidation(t *testing.T) {
	srv := NewServer("0123456789abcdef0123456789abcdef")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Unauthenticated GET / and /api/state must return 401
	for _, path := range []string{"/", "/api/state", "/api/preflight"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s expected 401, got %d", path, resp.StatusCode)
		}
	}

	// 2. Exchange ?auth= token for HttpOnly cookie (disable redirect follow to inspect Set-Cookie)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(ts.URL + "/?auth=0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("auth exchange failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after auth, got %d", resp.StatusCode)
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly auth cookie, got %+v", cookies)
	}

	// 3. Cookie without CSRF header must still be rejected on API routes
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/state", nil)
	req.AddCookie(cookies[0])
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("state without CSRF failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without X-GPUBuddy-UI header, got %d", resp.StatusCode)
	}

	// 4. Cookie + X-GPUBuddy-UI header succeeds
	req.Header.Set(uiCSRFHeader, "1")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("authorized state failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on authorized /api/state, got %d", resp.StatusCode)
	}

	// 5. Invalid TTL on POST /api/start returns 400
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/start", bytes.NewBufferString(`{"ttl":"0s","mem":"4g","shm":"1g"}`))
	badReq.AddCookie(cookies[0])
	badReq.Header.Set(uiCSRFHeader, "1")
	resp, err = client.Do(badReq)
	if err != nil {
		t.Fatalf("bad start request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid TTL, got %d", resp.StatusCode)
	}
}
