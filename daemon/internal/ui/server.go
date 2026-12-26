// Package ui serves a hardened, zero-dependency local Host GUI for GPUBuddy
// embedded directly inside the `gpud` binary via go:embed.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jashndx/GPUBuddy/daemon/internal/docker"
	"github.com/jashndx/GPUBuddy/daemon/internal/preflight"
	"github.com/jashndx/GPUBuddy/daemon/internal/runner"
	"github.com/jashndx/GPUBuddy/daemon/internal/ttl"
)

//go:embed static/index.html
var staticFS embed.FS

const (
	authCookieName = "gpubuddy_ui_auth"
	uiCSRFHeader   = "X-GPUBuddy-UI"
	maxLogLines    = 80
)

// StartRequest is the JSON payload accepted by POST /api/start.
type StartRequest struct {
	TTL      string `json:"ttl"`
	GPU      string `json:"gpu"`
	NoGPU    bool   `json:"noGpu"`
	Memory   string `json:"mem"`
	ShmSize  string `json:"shm"`
	CPUs     string `json:"cpus"`
	Image    string `json:"image"`
	Wipe     bool   `json:"wipe"`
	NoTunnel bool   `json:"noTunnel"`
}

// PreflightResponse summarizes host readiness for the dashboard strip.
type PreflightResponse struct {
	Docker      bool   `json:"docker"`
	NVIDIA      bool   `json:"nvidia"`
	GPUName     string `json:"gpuName"`
	Cloudflared bool   `json:"cloudflared"`
	Image       bool   `json:"image"`
}

// StateResponse is returned by GET /api/state.
type StateResponse struct {
	Phase     string                `json:"phase"`
	Session   *runner.SessionInfo   `json:"session,omitempty"`
	Metrics   *preflight.GPUMetrics `json:"metrics,omitempty"`
	LastError string                `json:"lastError,omitempty"`
	Logs      []string              `json:"logs"`
}

// Server manages the local UI HTTP server and at most one active share session.
type Server struct {
	authToken string
	mu        sync.Mutex
	phase     string
	session   *runner.SessionInfo
	lastError string
	logs      []string
	cancel    context.CancelFunc
}

// NewServer constructs a UI server protected by a random 128-bit auth token.
func NewServer(authToken string) *Server {
	return &Server{
		authToken: authToken,
		phase:     "idle",
	}
}

func generateAuthToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) addLog(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.logs) >= maxLogLines {
		s.logs = s.logs[1:]
	}
	s.logs = append(s.logs, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), line))
}

func (s *Server) isAuthorized(r *http.Request) bool {
	if s.authToken == "" {
		return false
	}
	c, err := r.Cookie(authCookieName)
	if err != nil {
		return false
	}
	if len(c.Value) != len(s.authToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.authToken)) == 1
}

// Handler builds the HTTP router for the embedded dashboard and JSON API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if q := r.URL.Query().Get("auth"); q != "" && len(q) == len(s.authToken) &&
			subtle.ConstantTimeCompare([]byte(q), []byte(s.authToken)) == 1 {
			http.SetCookie(w, &http.Cookie{
				Name:     authCookieName,
				Value:    s.authToken,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		if !s.isAuthorized(r) {
			http.Error(w, "Unauthorized — open the URL printed by `gpud ui`.", http.StatusUnauthorized)
			return
		}
		data, err := staticFS.ReadFile("static/index.html")
		if err != nil {
			http.Error(w, "embedded UI missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/preflight", s.requireAPIAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		img := strings.TrimSpace(r.URL.Query().Get("image"))
		if img == "" {
			img = runner.DefaultImage
		}
		ctx := r.Context()
		resp := PreflightResponse{
			Docker:      preflight.CheckDocker(ctx) == nil,
			Cloudflared: preflight.CheckCloudflared() == nil,
		}
		if resp.Docker {
			resp.Image = docker.ImageExists(ctx, img)
		}
		if name, err := preflight.CheckNVIDIA(ctx, "0"); err == nil {
			resp.NVIDIA = true
			resp.GPUName = name
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("/api/state", s.requireAPIAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		resp := StateResponse{
			Phase:     s.phase,
			LastError: s.lastError,
			Logs:      append([]string(nil), s.logs...),
		}
		if s.session != nil {
			cp := *s.session
			resp.Session = &cp
		}
		s.mu.Unlock()

		if resp.Session != nil && !resp.Session.NoGPU {
			if m, err := preflight.QueryGPUMetrics(r.Context(), resp.Session.GPU); err == nil {
				resp.Metrics = &m
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("/api/start", s.requireAPIAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req StartRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		opts, err := validateStartRequest(req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		s.mu.Lock()
		if s.phase == "starting" || s.phase == "running" || s.phase == "stopping" {
			s.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": "a session is already active"})
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.phase = "starting"
		s.session = nil
		s.lastError = ""
		s.logs = nil
		s.cancel = cancel
		s.mu.Unlock()

		go func() {
			err := runner.ShareWithContext(ctx, opts, runner.ShareHooks{
				OnLog: s.addLog,
				OnReady: func(info runner.SessionInfo) {
					s.mu.Lock()
					s.phase = "running"
					s.session = &info
					s.mu.Unlock()
				},
				OnStop: func(reason string) {
					s.addLog("Session stopped: " + reason)
				},
			})
			s.mu.Lock()
			if err != nil && ctx.Err() == nil {
				s.lastError = err.Error()
				s.addLog("Error: " + err.Error())
			}
			s.phase = "idle"
			s.session = nil
			s.cancel = nil
			s.mu.Unlock()
		}()

		writeJSON(w, http.StatusAccepted, map[string]string{"status": "starting"})
	}))

	mux.HandleFunc("/api/stop", s.requireAPIAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.mu.Lock()
		cancel := s.cancel
		if cancel != nil {
			s.phase = "stopping"
		}
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
	}))

	return mux
}

func (s *Server) requireAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthorized(r) || r.Header.Get(uiCSRFHeader) != "1" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func validateStartRequest(req StartRequest) (runner.ShareOptions, error) {
	parsedTTL, err := ttl.Parse(req.TTL)
	if err != nil {
		return runner.ShareOptions{}, err
	}
	mem := strings.TrimSpace(req.Memory)
	if err := runner.ValidateMemoryArg("mem", mem); err != nil {
		return runner.ShareOptions{}, err
	}
	shm := strings.TrimSpace(req.ShmSize)
	if err := runner.ValidateMemoryArg("shm", shm); err != nil {
		return runner.ShareOptions{}, err
	}
	gpu := strings.TrimSpace(req.GPU)
	if gpu == "" {
		gpu = "0"
	}
	img := strings.TrimSpace(req.Image)
	if img == "" {
		img = runner.DefaultImage
	}
	return runner.ShareOptions{
		TTL:      parsedTTL,
		GPU:      gpu,
		NoGPU:    req.NoGPU,
		Memory:   mem,
		ShmSize:  shm,
		CPUs:     strings.TrimSpace(req.CPUs),
		Image:    img,
		Wipe:     req.Wipe,
		NoTunnel: req.NoTunnel,
	}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

// Run starts the loopback UI server on 127.0.0.1:0, optionally opens the browser,
// and tears down any active GPU session on Ctrl+C / SIGTERM.
func Run(autoOpen bool) error {
	authToken, err := generateAuthToken()
	if err != nil {
		return fmt.Errorf("generate UI auth token: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("bind local UI server: %w", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return fmt.Errorf("unexpected UI listener address %T", ln.Addr())
	}

	s := NewServer(authToken)
	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	launchURL := fmt.Sprintf("http://127.0.0.1:%d/?auth=%s", addr.Port, authToken)
	fmt.Println("============================================================")
	fmt.Println("  GPUBuddy Host GUI Running (loopback only)")
	fmt.Printf("  Open: %s\n", launchURL)
	fmt.Println("  Press Ctrl+C to shut down the GUI and any active session.")
	fmt.Println("============================================================")

	if autoOpen {
		openBrowser(launchURL)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		s.mu.Lock()
		cancel := s.cancel
		s.mu.Unlock()
		if cancel != nil {
			cancel()
			time.Sleep(1500 * time.Millisecond)
		}
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	err = httpSrv.Serve(ln)
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
