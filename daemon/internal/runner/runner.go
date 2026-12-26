// Package runner orchestrates the full GPUBuddy host lifecycle:
// share (preflight -> container -> proxy -> tunnel -> Join Code -> countdown -> cleanup),
// status, and kill.
package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jashndx/GPUBuddy/daemon/internal/docker"
	"github.com/jashndx/GPUBuddy/daemon/internal/joincode"
	"github.com/jashndx/GPUBuddy/daemon/internal/preflight"
	"github.com/jashndx/GPUBuddy/daemon/internal/proxy"
	"github.com/jashndx/GPUBuddy/daemon/internal/session"
	"github.com/jashndx/GPUBuddy/daemon/internal/ttl"
	"github.com/jashndx/GPUBuddy/daemon/internal/tunnel"
)

const (
	// DefaultImage is the Phase 1 isolated GPU runtime image tag.
	DefaultImage = "gpubuddy-runtime:dev"
)

// ShareOptions holds validated flags for `gpud share`.
type ShareOptions struct {
	TTL      time.Duration
	GPU      string
	NoGPU    bool
	Memory   string
	ShmSize  string
	CPUs     string
	Wipe     bool
	Image    string
	NoTunnel bool
}

// SessionInfo represents live session details pushed to callers (e.g., the Host GUI).
type SessionInfo struct {
	SessionID    string `json:"sessionId"`
	GPUName      string `json:"gpuName"`
	GPU          string `json:"gpu"`
	Endpoint     string `json:"endpoint"`
	WorkspaceDir string `json:"workspaceDir"`
	JoinCode     string `json:"joinCode"`
	ExpiresAt    string `json:"expiresAt"`
	NoGPU        bool   `json:"noGpu"`
}

// ShareHooks allows callers such as `gpud ui` to receive lifecycle events and logs
// while sharing the exact same container, proxy, tunnel, and cleanup logic as the CLI.
type ShareHooks struct {
	OnLog   func(line string)
	OnReady func(info SessionInfo)
	OnStop  func(reason string)
}

// Share starts an isolated GPU session, prints its Join Code, displays a live
// countdown, and guarantees cleanup on TTL expiry, SIGINT, or SIGTERM.
func Share(opts ShareOptions) error {
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	return ShareWithContext(ctx, opts, ShareHooks{})
}

// ShareWithContext runs the full share lifecycle under caller-controlled cancellation.
func ShareWithContext(ctx context.Context, opts ShareOptions, hooks ShareHooks) error {
	emit := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		fmt.Println(msg)
		if hooks.OnLog != nil {
			hooks.OnLog(msg)
		}
	}

	statePath, err := session.DefaultPath()
	if err != nil {
		return err
	}
	if existing, err := session.Load(statePath); err == nil {
		if docker.IsRunning(ctx, existing.ContainerName) {
			return fmt.Errorf("an active GPUBuddy session (%s) is already running. Run `gpud kill` first", existing.SessionID)
		}
		_ = session.Remove(statePath)
	}

	emit("Running pre-flight checks...")
	if err := preflight.CheckDocker(ctx); err != nil {
		return err
	}
	gpuName := "CPU Mode (no GPU)"
	if !opts.NoGPU {
		gpuName, err = preflight.CheckNVIDIA(ctx, opts.GPU)
		if err != nil {
			return err
		}
		if err := preflight.CheckNVIDIAContainerToolkit(ctx); err != nil {
			emit("Warning: %v", err)
		}
	} else {
		emit("Warning: --no-gpu enabled (CPU-only testing mode; GPU passthrough and nvidia-smi metrics disabled).")
	}
	if !opts.NoTunnel {
		if err := preflight.CheckCloudflared(); err != nil {
			return err
		}
	}

	sessionID, err := joincode.GenerateSessionID()
	if err != nil {
		return err
	}
	token, err := joincode.GenerateToken()
	if err != nil {
		return err
	}
	hostPort, err := docker.AllocateLocalPort()
	if err != nil {
		return err
	}

	workspaceDir := filepath.Join(os.TempDir(), "gpubuddy-"+sessionID)
	if err := os.MkdirAll(workspaceDir, 0o700); err != nil {
		return fmt.Errorf("create workspace directory %s: %w", workspaceDir, err)
	}

	containerName := "gpubuddy-" + sessionID
	ttlSeconds := ttl.Seconds(opts.TTL)
	startedAt := time.Now().UTC()
	expiresAt := startedAt.Add(opts.TTL)

	var (
		tun          *tunnel.Tunnel
		proxySrv     *proxy.Server
		containerUp  bool
		cleanupDone  bool
	)

	cleanup := func(reason string) {
		if cleanupDone {
			return
		}
		cleanupDone = true
		emit("Shutting down GPUBuddy session %s (%s)...", sessionID, reason)

		if tun != nil {
			tun.Stop()
			emit("  [ok] cloudflared tunnel terminated")
		}
		if proxySrv != nil {
			_ = proxySrv.Stop(context.Background())
		}
		if containerUp {
			if err := docker.RemoveContainer(context.Background(), containerName); err != nil {
				emit("  [warn] failed to remove container %s: %v", containerName, err)
			} else {
				emit("  [ok] container %s removed and VRAM released", containerName)
			}
		}
		_ = session.Remove(statePath)

		if opts.Wipe {
			if err := os.RemoveAll(workspaceDir); err != nil {
				emit("  [warn] failed to wipe workspace %s: %v", workspaceDir, err)
			} else {
				emit("  [ok] workspace wiped: %s", workspaceDir)
			}
		} else {
			emit("  [ok] workspace preserved: %s", workspaceDir)
		}
		if hooks.OnStop != nil {
			hooks.OnStop(reason)
		}
	}
	defer func() {
		cleanup("exit")
	}()

	emit("Starting isolated container %s (GPU %s: %s, mem=%s, shm=%s)...",
		containerName, opts.GPU, gpuName, opts.Memory, opts.ShmSize)

	// Match non-default Linux host UID:GID so the mode-0700 workspace bind mount stays writable.
	// On Windows, os.Getuid() returns -1 so container keeps its built-in UID 1000.
	containerUser := ""
	if uid, gid := os.Getuid(), os.Getgid(); uid > 0 && uid != 1000 && gid >= 0 {
		containerUser = fmt.Sprintf("%d:%d", uid, gid)
	}

	containerID, err := docker.StartContainer(ctx, docker.RunConfig{
		SessionID:     sessionID,
		ContainerName: containerName,
		Image:         opts.Image,
		GPU:           opts.GPU,
		NoGPU:         opts.NoGPU,
		Memory:        opts.Memory,
		ShmSize:       opts.ShmSize,
		CPUs:          opts.CPUs,
		User:          containerUser,
		HostPort:      hostPort,
		WorkspaceDir:  workspaceDir,
		Token:         token,
		TTLSeconds:    ttlSeconds,
	})
	if err != nil {
		return err
	}
	containerUp = true

	if err := waitForJupyter(ctx, hostPort, token, 45*time.Second); err != nil {
		if logs := docker.Logs(context.Background(), containerName, 50); logs != "" {
			return fmt.Errorf("container started (%s) but Jupyter did not become ready: %w\nRecent container logs:\n%s", containerName, err, logs)
		}
		return fmt.Errorf("container started (%s) but Jupyter did not become ready: %w", containerName, err)
	}

	proxySrv, err = proxy.Start(hostPort, token, func(mCtx context.Context) (preflight.GPUMetrics, error) {
		if opts.NoGPU {
			return preflight.GPUMetrics{
				Name:      "CPU Mode (no GPU)",
				GPUIndex:  "none",
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			}, nil
		}
		return preflight.QueryGPUMetrics(mCtx, opts.GPU)
	})
	if err != nil {
		return fmt.Errorf("start local reverse proxy: %w", err)
	}

	publicURL := fmt.Sprintf("http://127.0.0.1:%d", proxySrv.Port)
	if !opts.NoTunnel {
		emit("Opening cloudflared quick tunnel...")
		tun, err = tunnel.Start(ctx, proxySrv.Port, 30*time.Second)
		if err != nil {
			return fmt.Errorf("start cloudflared tunnel: %w", err)
		}
		publicURL = tun.URL
		// Quick tunnels need a few seconds for DNS + edge propagation before clients connect.
		emit("Waiting for Cloudflare tunnel edge to propagate...")
		if err := waitForEndpoint(ctx, publicURL, token, 20*time.Second); err != nil {
			emit("Warning: tunnel not yet reachable from this host (%v); it may still be propagating.", err)
		}
	}

	code, err := joincode.Encode(joincode.Payload{
		URL:       publicURL,
		Token:     token,
		GPU:       gpuName,
		ExpiresAt: expiresAt.Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("encode join code: %w", err)
	}

	_ = session.Save(statePath, session.State{
		SessionID:     sessionID,
		ContainerName: containerName,
		ContainerID:   containerID,
		GPU:           opts.GPU,
		GPUName:       gpuName,
		Memory:        opts.Memory,
		ShmSize:       opts.ShmSize,
		WorkspaceDir:  workspaceDir,
		WipeOnExit:    opts.Wipe,
		TunnelURL:     publicURL,
		LocalPort:     hostPort,
		ProxyPort:     proxySrv.Port,
		PID:           os.Getpid(),
		StartedAt:     startedAt.Format(time.RFC3339),
		ExpiresAt:     expiresAt.Format(time.RFC3339),
	})

	emit("GPUBuddy session ready: %s (%s)", sessionID, publicURL)
	if hooks.OnReady != nil {
		hooks.OnReady(SessionInfo{
			SessionID:    sessionID,
			GPUName:      gpuName,
			GPU:          opts.GPU,
			Endpoint:     publicURL,
			WorkspaceDir: workspaceDir,
			JoinCode:     code,
			ExpiresAt:    expiresAt.Format(time.RFC3339),
			NoGPU:        opts.NoGPU,
		})
	}

	fmt.Println()
	fmt.Println("============================================================")
	fmt.Printf("  GPUBuddy Session Ready: %s\n", sessionID)
	fmt.Printf("  GPU:       %s (index %s)\n", gpuName, opts.GPU)
	fmt.Printf("  Endpoint:  %s\n", publicURL)
	fmt.Printf("  Workspace: %s\n", workspaceDir)
	fmt.Printf("  Expires:   %s\n", expiresAt.Local().Format(time.RFC1123))
	fmt.Println("------------------------------------------------------------")
	fmt.Println("  JOIN CODE (paste into VS Code: GPUBuddy: Connect with Code):")
	fmt.Printf("  %s\n", code)
	fmt.Println("  SECURITY: Share privately only — anyone with this code has full container access until TTL or `gpud kill`.")
	fmt.Println("============================================================")
	fmt.Println("Press Ctrl+C or run `gpud kill` to terminate and release VRAM.")

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var tunDone <-chan struct{}
	if tun != nil {
		tunDone = tun.Done()
	}
	dockerMisses := 0
	lastDockerCheck := time.Now()

	for {
		remaining := time.Until(expiresAt)
		if remaining <= 0 {
			cleanup("TTL expired")
			return nil
		}
		fmt.Printf("\rTime remaining: %s   ", ttl.FormatCountdown(remaining))

		select {
		case <-ctx.Done():
			cleanup("signal received")
			return nil
		case <-tunDone:
			err := tun.Err()
			cleanup("cloudflared tunnel exited unexpectedly")
			if err != nil {
				return fmt.Errorf("cloudflared tunnel crashed: %w", err)
			}
			return fmt.Errorf("cloudflared tunnel exited unexpectedly")
		case <-ticker.C:
			// Poll Docker every 5s (not every 1s) to avoid spawning excess docker.exe processes on Windows,
			// and only tear down on a definitive stopped/missing status.
			if time.Since(lastDockerCheck) < 5*time.Second {
				continue
			}
			lastDockerCheck = time.Now()
			running, definitive := docker.InspectRunning(context.Background(), containerName)
			if definitive && !running {
				dockerMisses++
				if dockerMisses >= 2 {
					cleanup("container exited")
					return nil
				}
			} else if running {
				dockerMisses = 0
			}
		}
	}
}

// Status prints information about the currently active GPUBuddy session.
func Status() error {
	statePath, err := session.DefaultPath()
	if err != nil {
		return err
	}
	st, err := session.Load(statePath)
	if err != nil {
		if errors.Is(err, session.ErrNoSession) {
			fmt.Println("No active GPUBuddy session.")
			return nil
		}
		return err
	}

	running := docker.IsRunning(context.Background(), st.ContainerName)
	exp, _ := time.Parse(time.RFC3339, st.ExpiresAt)
	remaining := time.Until(exp)

	if !running {
		_ = session.Remove(statePath)
		fmt.Printf("No active GPUBuddy session (pruned stale session %s; workspace: %s).\n", st.SessionID, st.WorkspaceDir)
		return nil
	}

	fmt.Printf("Session ID:  %s\n", st.SessionID)
	fmt.Printf("Status:      RUNNING\n")
	fmt.Printf("GPU:         %s (index %s)\n", st.GPUName, st.GPU)
	fmt.Printf("Container:   %s\n", st.ContainerName)
	fmt.Printf("Memory/SHM:  %s / %s\n", st.Memory, st.ShmSize)
	fmt.Printf("Endpoint:    %s\n", st.TunnelURL)
	fmt.Printf("Workspace:   %s\n", st.WorkspaceDir)
	fmt.Printf("Remaining:   %s (expires %s)\n", ttl.FormatCountdown(remaining), exp.Local().Format(time.RFC1123))
	return nil
}

// Kill signals the running `gpud share` process (if alive) to shut down cleanly,
// waits up to 5s, and always ensures the container is removed and state cleared.
func Kill() error {
	statePath, err := session.DefaultPath()
	if err != nil {
		return err
	}
	st, err := session.Load(statePath)
	if err != nil {
		if errors.Is(err, session.ErrNoSession) {
			fmt.Println("No active GPUBuddy session to kill.")
			return nil
		}
		return err
	}

	if st.PID > 0 {
		if proc, err := os.FindProcess(st.PID); err == nil {
			// On Windows, SIGTERM is unsupported and returns an error immediately; skip waiting if signaling fails.
			if sigErr := proc.Signal(syscall.SIGTERM); sigErr == nil {
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					if _, err := session.Load(statePath); errors.Is(err, session.ErrNoSession) {
						fmt.Printf("Session %s terminated cleanly.\n", st.SessionID)
						return nil
					}
					time.Sleep(250 * time.Millisecond)
				}
			}
		}
	}

	// Fallback: force-remove container and clear stale state.
	if err := docker.RemoveContainer(context.Background(), st.ContainerName); err != nil {
		return err
	}
	_ = session.Remove(statePath)
	if st.WipeOnExit && st.WorkspaceDir != "" {
		_ = os.RemoveAll(st.WorkspaceDir)
		fmt.Printf("Session %s force-stopped; container removed and workspace wiped: %s\n", st.SessionID, st.WorkspaceDir)
	} else {
		fmt.Printf("Session %s force-stopped; container removed and workspace preserved: %s\n", st.SessionID, st.WorkspaceDir)
	}
	return nil
}

func waitForJupyter(ctx context.Context, port int, token string, timeout time.Duration) error {
	return waitForEndpoint(ctx, fmt.Sprintf("http://127.0.0.1:%d", port), token, timeout)
}

func waitForEndpoint(ctx context.Context, baseURL, token string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 5 * time.Second}
	checkURL := fmt.Sprintf("%s/api/status?token=%s", strings.TrimRight(baseURL, "/"), token)

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		resp, err := client.Get(checkURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("timed out after %s waiting for /api/status", timeout)
}

var memSizeRe = regexp.MustCompile(`^[1-9][0-9]*[bkmg]?$`)

// ValidateMemoryArg validates Docker --memory / --shm-size values (e.g., 512m, 2g, 16g).
func ValidateMemoryArg(name, val string) error {
	s := strings.TrimSpace(strings.ToLower(val))
	if !memSizeRe.MatchString(s) {
		return fmt.Errorf("--%s must be a positive Docker size like 512m, 2g, or 16g (got %q)", name, val)
	}
	return nil
}
