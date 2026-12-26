// Package docker builds hardened Docker CLI arguments and manages container lifecycle.
package docker

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultPidsLimit protects the host from fork bombs or runaway multiprocessing.
const DefaultPidsLimit = 512

// RunConfig configures a GPUBuddy isolated runtime container.
type RunConfig struct {
	SessionID     string
	ContainerName string
	Image         string
	GPU           string
	NoGPU         bool
	Memory        string
	ShmSize       string
	CPUs          string
	PidsLimit     int
	User          string
	HostPort      int
	WorkspaceDir  string
	Token         string
	TTLSeconds    int64
}

// AllocateLocalPort reserves and returns a free TCP port on 127.0.0.1.
func AllocateLocalPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate local loopback port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("unexpected listener address type %T", ln.Addr())
	}
	return addr.Port, nil
}

// BuildRunArgs produces hardened `docker run` arguments.
// Never uses --network=host and never mounts /var/run/docker.sock.
func BuildRunArgs(cfg RunConfig) ([]string, error) {
	if strings.TrimSpace(cfg.ContainerName) == "" {
		return nil, fmt.Errorf("container name is required")
	}
	if strings.TrimSpace(cfg.Image) == "" {
		return nil, fmt.Errorf("image is required")
	}
	if !cfg.NoGPU && strings.TrimSpace(cfg.GPU) == "" {
		return nil, fmt.Errorf("gpu index is required")
	}
	if strings.TrimSpace(cfg.Memory) == "" {
		return nil, fmt.Errorf("memory limit is required")
	}
	if strings.TrimSpace(cfg.ShmSize) == "" {
		cfg.ShmSize = "2g"
	}
	if cfg.PidsLimit <= 0 {
		cfg.PidsLimit = DefaultPidsLimit
	}
	if cfg.HostPort < 1024 || cfg.HostPort > 65535 {
		return nil, fmt.Errorf("host port %d must be between 1024 and 65535", cfg.HostPort)
	}
	if strings.TrimSpace(cfg.WorkspaceDir) == "" {
		return nil, fmt.Errorf("workspace directory is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("token is required")
	}
	if cfg.TTLSeconds <= 0 {
		return nil, fmt.Errorf("TTLSeconds must be positive")
	}

	args := []string{
		"run", "-d", "--rm",
		"--name", cfg.ContainerName,
		"--label", "gpubuddy.session=" + cfg.SessionID,
		"--shm-size=" + cfg.ShmSize,
		"--memory=" + cfg.Memory,
		fmt.Sprintf("--pids-limit=%d", cfg.PidsLimit),
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"-p", fmt.Sprintf("127.0.0.1:%d:8888", cfg.HostPort),
		"-v", cfg.WorkspaceDir + ":/workspace",
	}

	if !cfg.NoGPU {
		args = append(args, "--gpus", "device="+cfg.GPU)
	}

	if strings.TrimSpace(cfg.CPUs) != "" {
		args = append(args, "--cpus="+strings.TrimSpace(cfg.CPUs))
	}

	// On multi-user Linux hosts where UID != 1000, match the host UID:GID so the
	// mode-0700 workspace bind mount stays writable while keeping strict owner-only perms.
	if strings.TrimSpace(cfg.User) != "" {
		args = append(args,
			"--user", strings.TrimSpace(cfg.User),
			"-e", "HOME=/tmp",
			"-e", "JUPYTER_CONFIG_DIR=/tmp/.jupyter",
			"-e", "JUPYTER_DATA_DIR=/tmp/.local/share/jupyter",
			"-e", "JUPYTER_RUNTIME_DIR=/tmp/.local/share/jupyter/runtime",
		)
	}

	args = append(args,
		// Pass JUPYTER_TOKEN by name only; StartContainer supplies the value via cmd.Env
		// so the secret is never visible in process argv / `ps`.
		"-e", "JUPYTER_TOKEN",
		"-e", fmt.Sprintf("AUTO_TTL_SECONDS=%d", cfg.TTLSeconds),
		"-e", "SESSION_ID="+cfg.SessionID,
		"-e", "JUPYTER_PORT=8888",
		cfg.Image,
	)
	return args, nil
}

// Logs returns the last tailLines of combined container stdout/stderr for failure diagnostics.
func Logs(ctx context.Context, containerName string, tailLines int) string {
	if tailLines <= 0 {
		tailLines = 50
	}
	lCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(lCtx, "docker", "logs", "--tail", fmt.Sprintf("%d", tailLines), containerName)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// StartContainer runs `docker run -d ...` and returns the trimmed container ID.
func StartContainer(ctx context.Context, cfg RunConfig) (string, error) {
	args, err := BuildRunArgs(cfg)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(), "JUPYTER_TOKEN="+cfg.Token)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("start container %s failed: %w (%s)", cfg.ContainerName, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// RemoveContainer force-kills and removes the container so CUDA processes exit and VRAM is freed.
func RemoveContainer(ctx context.Context, containerName string) error {
	rmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rmCtx, "docker", "rm", "-f", containerName)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(strings.ToLower(msg), "no such container") {
			return nil
		}
		return fmt.Errorf("remove container %s: %w (%s)", containerName, err, msg)
	}
	return nil
}

// InspectRunning distinguishes a genuinely stopped/missing container (definitive=true)
// from a transient docker CLI error or timeout (definitive=false) so slow Docker Desktop
// calls never falsely tear down a healthy long-running session.
func InspectRunning(ctx context.Context, containerName string) (running bool, definitive bool) {
	chkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(chkCtx, "docker", "inspect", "-f", "{{.State.Running}}", containerName)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "no such container") || strings.Contains(lower, "no such object") {
			return false, true
		}
		return false, false
	}
	if msg == "true" {
		return true, true
	}
	if msg == "false" {
		return false, true
	}
	return false, false
}

// IsRunning reports whether a container exists and is currently running.
func IsRunning(ctx context.Context, containerName string) bool {
	running, _ := InspectRunning(ctx, containerName)
	return running
}

// ImageExists reports whether the given Docker image tag exists locally.
func ImageExists(ctx context.Context, image string) bool {
	chkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(chkCtx, "docker", "image", "inspect", image)
	return cmd.Run() == nil
}
