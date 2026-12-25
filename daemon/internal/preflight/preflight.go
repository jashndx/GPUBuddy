// Package preflight verifies host prerequisites (Docker, NVIDIA GPU, cloudflared)
// and queries GPU utilization metrics via nvidia-smi.
package preflight

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// GPUMetrics captures a single snapshot from nvidia-smi.
type GPUMetrics struct {
	Name           string  `json:"name"`
	UtilizationPct int     `json:"utilizationPct"`
	MemoryUsedMB   int     `json:"memoryUsedMB"`
	MemoryTotalMB  int     `json:"memoryTotalMB"`
	Timestamp      string  `json:"timestamp"`
	GPUIndex       string  `json:"gpu"`
	MemoryUsedPct  float64 `json:"memoryUsedPct"`
}

// CheckDocker verifies the docker CLI exists and the Docker daemon is reachable.
func CheckDocker(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return fmt.Errorf("docker CLI not found in PATH.\n  Install Docker Engine (Linux) or Docker Desktop with WSL2 (Windows): https://docs.docker.com/get-docker/")
	}
	checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, "docker", "info", "--format", "{{.ServerVersion}}")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("Docker daemon is not running or unreachable.\n  Start Docker and retry. Details: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// CheckNVIDIA verifies nvidia-smi works and returns the selected GPU's name.
func CheckNVIDIA(ctx context.Context, gpuIndex string) (string, error) {
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		return "", fmt.Errorf("nvidia-smi not found in PATH.\n  Install NVIDIA GPU drivers (and WSL2 CUDA support on Windows) before sharing a GPU.")
	}
	m, err := QueryGPUMetrics(ctx, gpuIndex)
	if err != nil {
		return "", fmt.Errorf("failed to query GPU %q via nvidia-smi.\n  Verify your GPU index and NVIDIA driver: %w", gpuIndex, err)
	}
	return m.Name, nil
}

// CheckNVIDIAContainerToolkit performs a fast check that Docker exposes the nvidia runtime or CDI.
func CheckNVIDIAContainerToolkit(ctx context.Context) error {
	checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, "docker", "info", "--format", "{{json .Runtimes}}")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not inspect Docker runtimes: %s", strings.TrimSpace(string(out)))
	}
	lower := strings.ToLower(string(out))
	// On Linux/WSL2 Docker Desktop with GPU support, nvidia appears in runtimes or CDI handles --gpus.
	if strings.Contains(lower, "nvidia") {
		return nil
	}
	// Do not hard-fail if CDI is enabled without legacy runtime name; warn via returned message only if needed.
	return fmt.Errorf("NVIDIA Container Toolkit runtime not detected in Docker.\n  Linux: https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html\n  Windows: Enable WSL2 backend + NVIDIA GPU support in Docker Desktop.")
}

// CheckCloudflared verifies the cloudflared CLI is available.
func CheckCloudflared() error {
	if _, err := exec.LookPath("cloudflared"); err != nil {
		return fmt.Errorf("cloudflared not found in PATH.\n  Install Cloudflare Tunnel CLI: https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/\n  (Tip: pass --no-tunnel only for local-only testing.)")
	}
	return nil
}

// QueryGPUMetrics runs nvidia-smi and parses name, utilization, and memory usage.
func QueryGPUMetrics(ctx context.Context, gpuIndex string) (GPUMetrics, error) {
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{
		"--id=" + gpuIndex,
		"--query-gpu=name,utilization.gpu,memory.used,memory.total",
		"--format=csv,noheader,nounits",
	}
	cmd := exec.CommandContext(qCtx, "nvidia-smi", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return GPUMetrics{}, fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return ParseMetricsCSV(strings.TrimSpace(string(out)), gpuIndex, time.Now().UTC())
}

// ParseMetricsCSV parses one line of `nvidia-smi --format=csv,noheader,nounits`.
func ParseMetricsCSV(line, gpuIndex string, now time.Time) (GPUMetrics, error) {
	parts := strings.Split(line, ",")
	if len(parts) < 4 {
		return GPUMetrics{}, fmt.Errorf("unexpected nvidia-smi output: %q", line)
	}
	name := strings.TrimSpace(parts[0])
	util, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return GPUMetrics{}, fmt.Errorf("parse utilization %q: %w", parts[1], err)
	}
	used, err := strconv.Atoi(strings.TrimSpace(parts[2]))
	if err != nil {
		return GPUMetrics{}, fmt.Errorf("parse memory used %q: %w", parts[2], err)
	}
	total, err := strconv.Atoi(strings.TrimSpace(parts[3]))
	if err != nil {
		return GPUMetrics{}, fmt.Errorf("parse memory total %q: %w", parts[3], err)
	}
	var usedPct float64
	if total > 0 {
		usedPct = float64(used) / float64(total) * 100.0
	}
	return GPUMetrics{
		Name:           name,
		UtilizationPct: util,
		MemoryUsedMB:   used,
		MemoryTotalMB:  total,
		MemoryUsedPct:  usedPct,
		GPUIndex:       gpuIndex,
		Timestamp:      now.Format(time.RFC3339),
	}, nil
}
