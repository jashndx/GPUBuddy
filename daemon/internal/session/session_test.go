package session

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestSessionSaveLoadRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")

	if _, err := Load(path); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expected ErrNoSession, got %v", err)
	}

	want := State{
		SessionID:     "abc123",
		ContainerName: "gpubuddy-abc123",
		GPU:           "0",
		GPUName:       "RTX 4060",
		WorkspaceDir:  "/tmp/gpubuddy-abc123",
		PID:           1234,
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got != want {
		t.Fatalf("mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	if err := Remove(path); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, err := Load(path); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expected ErrNoSession after Remove, got %v", err)
	}
}
