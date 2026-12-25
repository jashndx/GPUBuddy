// Package session persists the active GPUBuddy session metadata atomically
// to ~/.gpubuddy/session.json (mode 0600) so `gpud status` and `gpud kill` work
// across terminals.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNoSession indicates no active session file exists.
var ErrNoSession = errors.New("no active GPUBuddy session found")

// State stores metadata for the currently active host session.
// Note: Token is stored in a mode-0600 user-private file only; never printed in status output.
type State struct {
	SessionID     string `json:"sessionId"`
	ContainerName string `json:"containerName"`
	ContainerID   string `json:"containerId"`
	GPU           string `json:"gpu"`
	GPUName       string `json:"gpuName"`
	Memory        string `json:"memory"`
	ShmSize       string `json:"shmSize"`
	WorkspaceDir  string `json:"workspaceDir"`
	WipeOnExit    bool   `json:"wipeOnExit"`
	TunnelURL     string `json:"tunnelUrl"`
	LocalPort     int    `json:"localPort"`
	ProxyPort     int    `json:"proxyPort"`
	PID           int    `json:"pid"`
	StartedAt     string `json:"startedAt"`
	ExpiresAt     string `json:"expiresAt"`
}

// DefaultPath returns ~/.gpubuddy/session.json.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate user home directory: %w", err)
	}
	return filepath.Join(home, ".gpubuddy", "session.json"), nil
}

// Save writes State atomically with owner-only permissions (0600).
func Save(path string, st State) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session directory: %w", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session state: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp session file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit session file: %w", err)
	}
	return nil
}

// Load reads State from path, returning ErrNoSession if the file does not exist.
func Load(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, ErrNoSession
		}
		return State{}, fmt.Errorf("read session file: %w", err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("parse session file: %w", err)
	}
	return st, nil
}

// Remove deletes the session state file if present.
func Remove(path string) error {
	err := os.Remove(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove session file: %w", err)
	}
	return nil
}
