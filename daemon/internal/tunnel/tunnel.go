// Package tunnel manages a cloudflared quick tunnel and extracts its public URL.
package tunnel

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const maxCapturedLines = 10

type lineRing struct {
	mu    sync.Mutex
	lines []string
}

func (r *lineRing) add(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) >= maxCapturedLines {
		r.lines = r.lines[1:]
	}
	r.lines = append(r.lines, trimmed)
}

func (r *lineRing) dump() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n  ")
}

// tryCloudflareURLRe matches ephemeral quick-tunnel URLs printed by cloudflared.
var tryCloudflareURLRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// Tunnel represents a running cloudflared quick tunnel process.
type Tunnel struct {
	URL    string
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan struct{}
	waitMu sync.Mutex
	err    error
	once   sync.Once
}

// Done is closed when the cloudflared process exits (cleanly or unexpectedly).
func (t *Tunnel) Done() <-chan struct{} {
	if t == nil {
		return nil
	}
	return t.done
}

// Err returns the exit error of the cloudflared process after Done() closes.
func (t *Tunnel) Err() error {
	if t == nil {
		return nil
	}
	t.waitMu.Lock()
	defer t.waitMu.Unlock()
	return t.err
}

// ExtractURL returns the first https://*.trycloudflare.com URL found in text.
func ExtractURL(text string) (string, bool) {
	match := tryCloudflareURLRe.FindString(text)
	if match == "" {
		return "", false
	}
	return match, true
}

// Start launches `cloudflared tunnel --url http://127.0.0.1:<localPort>` and waits
// up to timeout for the assigned trycloudflare.com URL.
func Start(parentCtx context.Context, localPort int, timeout time.Duration) (*Tunnel, error) {
	ctx, cancel := context.WithCancel(parentCtx)
	targetURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	cmd := exec.CommandContext(ctx, "cloudflared", "tunnel", "--no-autoupdate", "--url", targetURL)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("cloudflared stderr pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("cloudflared stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start cloudflared: %w", err)
	}

	urlCh := make(chan string, 1)
	recent := &lineRing{}
	scan := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			recent.add(line)
			if found, ok := ExtractURL(line); ok {
				select {
				case urlCh <- found:
				default:
				}
			}
		}
	}
	go scan(stderr)
	go scan(stdout)

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case assigned := <-urlCh:
		t := &Tunnel{
			URL:    assigned,
			cmd:    cmd,
			cancel: cancel,
			done:   make(chan struct{}),
		}
		go func() {
			err := cmd.Wait()
			t.waitMu.Lock()
			t.err = err
			t.waitMu.Unlock()
			close(t.done)
		}()
		return t, nil
	case <-timer.C:
		cancel()
		_ = cmd.Wait()
		if detail := recent.dump(); detail != "" {
			return nil, fmt.Errorf("timed out after %s waiting for cloudflared URL. Recent output:\n  %s", timeout, detail)
		}
		return nil, fmt.Errorf("timed out after %s waiting for cloudflared URL", timeout)
	case <-parentCtx.Done():
		cancel()
		_ = cmd.Wait()
		return nil, parentCtx.Err()
	}
}

// Stop terminates the cloudflared process immediately and waits for exit.
func (t *Tunnel) Stop() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		if t.cancel != nil {
			t.cancel()
		}
		if t.cmd != nil && t.cmd.Process != nil {
			_ = t.cmd.Process.Kill()
		}
		if t.done != nil {
			select {
			case <-t.done:
			case <-time.After(3 * time.Second):
			}
		}
	})
}
