package docker

import (
	"slices"
	"testing"
)

func TestBuildRunArgsSecurityFlags(t *testing.T) {
	args, err := BuildRunArgs(RunConfig{
		SessionID:     "abc123def456",
		ContainerName: "gpubuddy-abc123def456",
		Image:         "gpubuddy-runtime:dev",
		GPU:           "0",
		Memory:        "16g",
		ShmSize:       "2g",
		HostPort:      18888,
		WorkspaceDir:  "/tmp/gpubuddy-abc123def456",
		Token:         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TTLSeconds:    7200,
	})
	if err != nil {
		t.Fatalf("BuildRunArgs failed: %v", err)
	}

	required := []string{
		"--rm",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--shm-size=2g",
		"--memory=16g",
		"--pids-limit=512",
		"device=0",
		"127.0.0.1:18888:8888",
		"JUPYTER_TOKEN",
		"AUTO_TTL_SECONDS=7200",
	}
	for _, want := range required {
		if !slices.Contains(args, want) {
			t.Errorf("missing required arg %q in %v", want, args)
		}
	}

	// Ensure secret token value itself never appears on argv.
	secretArg := "JUPYTER_TOKEN=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if slices.Contains(args, secretArg) {
		t.Error("secret token value must not be passed inline in docker run argv")
	}

	forbidden := []string{"--network=host", "--privileged", "/var/run/docker.sock:/var/run/docker.sock"}
	for _, bad := range forbidden {
		if slices.Contains(args, bad) {
			t.Errorf("forbidden arg %q present in %v", bad, args)
		}
	}
}

func TestBuildRunArgsCustomUserAndCPUs(t *testing.T) {
	args, err := BuildRunArgs(RunConfig{
		SessionID:     "abc123def456",
		ContainerName: "gpubuddy-abc123def456",
		Image:         "gpubuddy-runtime:dev",
		GPU:           "0",
		Memory:        "8g",
		ShmSize:       "2g",
		CPUs:          "4",
		User:          "1001:1001",
		HostPort:      18888,
		WorkspaceDir:  "/tmp/gpubuddy-abc123def456",
		Token:         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TTLSeconds:    600,
	})
	if err != nil {
		t.Fatalf("BuildRunArgs failed: %v", err)
	}
	for _, want := range []string{"--cpus=4", "--user", "1001:1001", "HOME=/tmp"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing expected arg %q in %v", want, args)
		}
	}
}

func TestBuildRunArgsNoGPU(t *testing.T) {
	args, err := BuildRunArgs(RunConfig{
		SessionID:     "cpu123",
		ContainerName: "gpubuddy-cpu123",
		Image:         "gpubuddy-runtime:dev",
		NoGPU:         true,
		Memory:        "4g",
		ShmSize:       "1g",
		HostPort:      18888,
		WorkspaceDir:  "/tmp/gpubuddy-cpu123",
		Token:         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TTLSeconds:    600,
	})
	if err != nil {
		t.Fatalf("BuildRunArgs failed: %v", err)
	}
	if slices.Contains(args, "--gpus") {
		t.Errorf("expected --gpus to be omitted when NoGPU=true, got %v", args)
	}
}
