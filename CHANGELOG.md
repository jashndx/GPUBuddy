# Changelog

All notable changes to **GPUBuddy** are documented in this file.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and [Semantic Versioning](https://semver.org/).

## [0.6.1] - 2026-12-26 (Fix Premature Session Shutdown on Slow Docker Desktop)

### Fixed
- `daemon/internal/docker/docker.go`: Added `InspectRunning()` returning `(running, definitive)` with a `10s` timeout so transient Docker CLI timeouts/errors are never mistaken for a stopped container.
- `daemon/internal/runner/runner.go`: Poll Docker every `5s` instead of every `1s` (5× less process churn on Windows) and only trigger `cleanup("container exited")` on two consecutive **definitive** stopped/missing results. Fixes healthy sessions being prematurely killed by slow `docker inspect` calls.

## [0.6.0] - 2026-12-26 (Zero-Dependency Host GUI: `gpud ui`)

### Added
- `daemon/internal/ui/static/index.html`: Clean, minimal, dark single-card Host GUI (zero external CDN dependencies) with pre-flight readiness pills (`Docker`, `NVIDIA GPU`, `cloudflared`, `Runtime Img`), session form (`TTL`, `GPU`, `Memory`, `SHM`, optional `CPUs`, `Image`, `Wipe`, `--no-gpu`, `--no-tunnel`), live Join Code copy box, real-time countdown, GPU/VRAM progress bar, and collapsible activity log.
- `daemon/internal/ui/server.go`: Loopback-only (`127.0.0.1:0`) HTTP server embedding `index.html` via `go:embed`, protected by a random 128-bit `?auth=` token exchanged for an `HttpOnly; SameSite=Strict` cookie plus `X-GPUBuddy-UI: 1` CSRF header on API routes. Auto-opens the default browser and tears down active sessions on `Ctrl+C` / `SIGTERM`.
- `daemon/internal/ui/server_test.go`: `httptest` suite covering `401` rejection (no cookie / missing CSRF header), cookie exchange, authorized `/api/state`, and `400` validation error on invalid TTL.
- `daemon/internal/runner/runner.go`: Added `ShareWithContext` + `ShareHooks` so CLI and GUI share the exact same container/proxy/tunnel/cleanup lifecycle.
- `daemon/internal/docker/docker.go`: Added `ImageExists()` helper for GUI pre-flight check.
- `daemon/cmd/gpud/main.go`: Added `gpud ui [--no-open]` subcommand and made zero-arg invocation (e.g., double-clicking `gpud.exe`) open the Host GUI automatically.
- `vscode-extension/`: Added `.vscodeignore`, `README.md`, `LICENSE`, and packaged `gpubuddy-vscode-0.5.0.vsix` (`19.35 KB`).

### Verified
- `go vet ./...` clean; **`9/9` Go test packages passed** (including `internal/ui`).
- Cross-compiled single-file binaries with embedded GUI: `dist/gpud-windows-amd64.exe` (`11.68 MB`) and `dist/gpud-linux-amd64` (`11.50 MB`).

## [0.5.0-alpha] - 2026-12-26 (Initial Verified Release on `main`)

### Summary
- Merged Phases 1–3 (`runtime/`, `daemon/`, `vscode-extension/`), CI (`.github/workflows/ci.yml`), live stress/smoke tests, and all real-world fixes discovered during end-to-end testing (non-root `JUPYTER_CONFIG_DIR`, `USER_SITE`/`PATH` `!pip install` UX, `--no-gpu` testing flag, `cloudflared` warmup, direct `node:tls` ping, and loopback TCP→TLS bridge bypassing VS Code `@vscode/proxy-agent` / `node-fetch` stalls).
- Aligned versions to `0.5.0` across `daemon/cmd/gpud/main.go` and `vscode-extension/package.json`.
- Added an honest **Verified Status** matrix to `README.md` (CPU + `cloudflared` + VS Code E2E verified live; real NVIDIA `--gpu` + `nvidia-smi` VRAM release ready and pending GPU hardware).

## [0.4.6] - 2026-12-25 (Loopback TCP→TLS Bridge for VS Code Jupyter Extension)

### Added
- `vscode-extension/src/bridge.ts` & `src/test/bridge.test.ts`: Zero-dependency loopback-only (`127.0.0.1:0`) TCP→TLS bridge that rewrites `Host`/`Origin` (and forces `Connection: close` for non-Upgrade HTTP while preserving full-duplex Jupyter WebSocket `Upgrade` connections).
- `vscode-extension/src/extension.ts`: Automatically starts the local TLS bridge for remote `https://` Join Codes and hands `http://127.0.0.1:<bridge-port>/?token=...` to `ms-toolsai.jupyter` so notebook kernels bypass VS Code `@vscode/proxy-agent` / `node-fetch` stalls while keeping strict TLS encryption over the wire to Cloudflare.

### Verified
- `npm run compile && npm test`: **0 errors, 9/9 passed** (`225ms`).
- Live bridge test against `https://attorney-caught-combinations-exemption.trycloudflare.com`: `/api/status` (`200`, `2577ms`), `/api/kernelspecs` (`200`, `1603ms`), `/api/kernels` (`200`, `1120ms`).

## [0.4.5] - 2026-12-25 (Direct `node:tls` / `node:net` Ping Bypassing VS Code Proxy Agent)

### Fixed
- `vscode-extension/src/extension.ts`: Replaced `http`/`https.get` in `pingSession()` with a direct HTTP/1.1 GET over `node:tls` (`rejectUnauthorized: true`, SNI) / `node:net`. Fixes VS Code Electron `@vscode/proxy-agent` stalling before socket assignment (`20s` timeout with zero socket events). Verified live against `trycloudflare.com` (`HTTP/1.1 200 OK` + `Date` header).

## [0.4.4] - 2026-12-25 (VS Code Electron HTTPS Agent Fix & Output Channel)

### Fixed
- `vscode-extension/src/extension.ts`: Passed `agent: false` on `http`/`https.get` in `pingSession()` to bypass VS Code Electron's global agent/keep-alive pool quirks. Added a `GPUBuddy` Output Channel logging connection timing and errors (with token redacted).

## [0.4.3] - 2026-12-25 (Cloudflare Tunnel Cold-Start Timeout & Edge Warmup)

### Fixed
- `vscode-extension/src/extension.ts`: Raised `pingSession` timeout from `8s` to `20s` to accommodate Cloudflare Quick Tunnel cold-start DNS/TLS latency (measured `4.6s` cold / `2.5s` warm in live E2E test).
- `daemon/internal/runner/runner.go`: Added `waitForEndpoint` check against `<tunnelURL>/api/status` (up to `20s`) before printing the Join Code so the tunnel edge is warm before collaborators connect.

## [0.4.2] - 2026-12-25 (CPU-Only Testing Flag `--no-gpu`)

### Added
- `daemon/cmd/gpud/main.go`, `daemon/internal/runner/runner.go`, `daemon/internal/docker/docker.go`: Added `--no-gpu` flag to `gpud share` to skip `nvidia-smi` / `--gpus` and serve placeholder CPU metrics on `/gpubuddy/metrics`, enabling full two-machine `cloudflared` + VS Code testing without a GPU.
- `daemon/internal/docker/docker_test.go`: Added `TestBuildRunArgsNoGPU` verifying `--gpus` is omitted when `NoGPU=true`.

## [0.4.1] - 2026-12-25 (Pre-Release Review Fixes & CI)

### Fixed
- `daemon/internal/runner/runner.go` & `daemon/internal/docker/docker.go`: Match non-default Linux host UID:GID via `--user` (with writable `HOME=/tmp` and Jupyter env overrides) so mode-`0700` `/workspace` bind mounts stay writable when host UID ≠ `1000`.
- `daemon/internal/docker/docker.go` & `daemon/internal/runner/runner.go`: Capture recent container logs (`docker.Logs`) on startup failure before container cleanup removes it.
- `daemon/internal/tunnel/tunnel.go`: Ring-buffer the last 10 lines of `cloudflared` output and include them in timeout errors for actionable debugging.
- `daemon/internal/proxy/proxy.go`: Sweep expired client IP buckets when `len(rl.buckets) > 128` to keep memory bounded.
- `daemon/internal/joincode/joincode.go`: Strip trailing slashes from `url` on `Encode` / `Decode` for parity with `vscode-extension/src/joincode.ts`.
- `daemon/internal/session/session.go`: Fixed stale comment — session token is intentionally not persisted to disk.
- `ARCHITECTURE_DOCUMENTATION.md`: Replaced hardcoded local `file:///d:/...` links with portable relative repo links.
- Aligned version strings to `0.4.1` across `daemon/cmd/gpud/main.go`, `vscode-extension/package.json`, and `CHANGELOG.md`.

### Added
- `daemon/cmd/gpud/main.go`: Optional `--cpus` limit flag forwarded to `docker run`.
- `.github/workflows/ci.yml`: GitHub Actions CI running Runtime (Python + Bash), Daemon (Go `1.22` `go vet`, `go test -race`, `go build`), and VS Code Extension (`npm ci`, `npm test`).
- `README.md`: Documented Cloudflare Quick Tunnel limits (200 in-flight requests, no SLA, no SSE) and clarified `/gpubuddy/metrics` API vs. VS Code status bar scope.

## [0.4.0] - 2026-12-25 (End-to-End Edge-Case Hardening)

### Added / Hardened
- **Phase 1 (`runtime/`)**:
  - `runtime/jupyter_server_config.py`: Disabled unused browser terminal endpoint by default (`terminals_enabled = False`, opt-in via `GPUBUDDY_ENABLE_TERMINALS=1`) to shrink attack surface and silence `TermSocket` warning. Added unit test in `runtime/tests/test_jupyter_server_config.py`.
- **Phase 2 (`daemon/`)**:
  - `daemon/internal/docker/docker.go`: Added `--rm` (auto-removes exited container if `gpud` dies before cleanup) and `--pids-limit=512` (fork-bomb protection), verified in `docker_test.go`.
  - `daemon/internal/tunnel/tunnel.go`: Added `Done()` / `Err()` crash watcher so `gpud` immediately detects unexpected `cloudflared` exits instead of leaving a dead Join Code with a running container.
  - `daemon/internal/proxy/proxy.go`: Added per-client sliding-window rate limiter on `/gpubuddy/metrics` (`20 req / 10s`, returns HTTP `429` + `Retry-After: 10`), verified in `proxy_test.go`.
  - `daemon/internal/runner/runner.go`: Watches `tun.Done()`, tolerates transient Docker daemon hiccups (2-strike check), auto-prunes stale `~/.gpubuddy/session.json` in `gpud status`, and prints a Join Code private-sharing security notice.
- **Phase 3 (`vscode-extension/`)**:
  - `vscode-extension/src/joincode.ts`: Added `computeClockOffsetMs()` and `getAdjustedRemainingMs()` for HTTP `Date`-header clock-skew compensation, with unit tests in `joincode.test.ts`.
  - `vscode-extension/src/extension.ts`: Persists session metadata in `globalState` and token in encrypted `vscode.SecretStorage` so status bar countdown survives folder opens/window reloads; adds 30s live heartbeat (3-strike transient tolerance, immediate disconnect on `401`/`403`); adds **`GPUBuddy: Copy Server URI`** command and status bar QuickPick menu (`Copy Server URI` / `Select Jupyter Kernel` / `Disconnect`).

### Verified
- Phase 1 Python `unittest`: **13/13 passed**
- Phase 1 `entrypoint.sh` tests: **18/18 passed**
- Phase 2 static Go audit: **17/17 `.go` files passed** (`go build`/`go test` still require Go 1.22+ installed)
- Phase 3 `npm run compile` + `npm test`: **0 errors, 7/7 passed**

### Rollback & Escape Plan
- All hardening changes are additive and backward-compatible; revert commit via `git revert` if needed. To re-enable Jupyter browser terminals, set `GPUBUDDY_ENABLE_TERMINALS=1`.

## [0.3.5] - 2026-12-25 (Fix Non-Root `!pip install` UX)

### Fixed
- `runtime/Dockerfile`: Pre-create `/home/gpubuddy/.local/bin` and Python's version-specific `site.getusersitepackages()` directory at build time and add `/home/gpubuddy/.local/bin` to `PATH`. Fixes `ModuleNotFoundError` immediately after `!pip install <pkg>` in running kernels and removes the `not on PATH` warning.

### Verified
- Live hardened container check (`--cap-drop=ALL --security-opt=no-new-privileges`): `EXISTS: True`, `IN_SYSPATH: True`, `BIN_IN_PATH: True`, live `pip install` → immediate `import` succeeded (`LIVE_IMPORT_OK: 1.17.0`).
- `runtime/tests/test_dockerfile_security.py`: **7/7 passed**.

## [0.3.4] - 2026-12-25 (Runtime Stress Test Suite)

### Added
- `runtime/tests/stress_test.py`: Safe, bounded live stress test suite covering in-container security posture (`uid`, `CapEff`, `NoNewPrivs`, read-only config, no `docker.sock`), 200-request concurrent HTTP auth flood (25 workers), `/dev/shm` 4-worker IPC (128 MB), cgroup OOM containment, crash-safe `AUTO_TTL_SECONDS` kill under CPU spin, and token non-leakage.

### Verified
- All 7 stress checks passed in 26s against `gpubuddy-runtime:dev` (100/100 HTTP 403 unauth, 100/100 HTTP 200 auth, 128 MB `/dev/shm` in 0.66s, `OOMKilled=true` exit 137, TTL stop in 6.5s exit 124).

## [0.3.3] - 2026-12-25 (Graceful Handling of Unregistered Jupyter Settings)

### Fixed
- `vscode-extension/src/extension.ts`: Gracefully handle missing/unregistered `jupyter.jupyterServerType` and `jupyter.jupyterServerURI` settings (when `ms-toolsai.jupyter` is absent or uses newer schema) without crashing; always copy the remote server URI to clipboard and display the live status bar countdown.

## [0.3.2] - 2026-12-25 (VS Code Extension Host `fetch` Hang Fix)

### Fixed
- `vscode-extension/src/extension.ts`: Replaced `fetch()` + `AbortController` in `pingSession()` with Node built-in `http`/`https` (`Connection: close`, `res.resume()`, hard 8s timeout, and `CancellationToken` support) to eliminate indefinite hangs in VS Code's Electron Extension Host. Made the verification progress notification cancellable.

### Added
- `vscode-extension/.vscode/launch.json` & `tasks.json` (local dev launch configs for `F5` debugging).

## [0.3.1] - 2026-12-25 (Live Docker Smoke Test Fix)

### Fixed
- `runtime/Dockerfile`: Set `JUPYTER_CONFIG_DIR=/home/${USER_NAME}/.jupyter` (writable by UID `1000`) while keeping `/etc/gpubuddy/jupyter_server_config.py` read-only (`0444`). Fixes `PermissionError: '/etc/gpubuddy/migrated'` caught during live Docker smoke testing.
- `runtime/smoke_test.sh`: Auto-detect `python3` vs `python` and convert temp bind-mount paths with `cygpath -w` on Windows Git Bash.

### Verified
- Live Docker smoke tests (`gpubuddy-runtime:dev` built on `python:3.11-slim`): **12/12 passed** (auth `403`/`200`, non-root UID `1000`, token non-leakage, `AUTO_TTL_SECONDS=5` auto-stop with exit code `124`).

## [0.3.0] - 2026-12-25 (Phase 3: VS Code Extension & Documentation)

### Added
- `vscode-extension/package.json` & `tsconfig.json`: VS Code extension manifest registering `GPUBuddy: Connect with Code` (`gpubuddy.connectWithCode`) and `GPUBuddy: Disconnect` (`gpubuddy.disconnect`), plus configurable `gpubuddy.warnBeforeExpiryMinutes`.
- `vscode-extension/src/joincode.ts`: Pure TypeScript Join Code decoder/validator (`GPUB-` prefix, base64url JSON, HTTPS/localhost check, `>= 32`-char token policy, ISO/RFC3339 expiry check), countdown formatter, and Jupyter URI builder.
- `vscode-extension/src/extension.ts`: Prompts for Join Code (masked input), validates expiry, pings `<url>/api/status?token=<token>`, updates VS Code status bar every second (`⚡ <gpu> • <HH:MM> left`) with 5-minute warning highlight + toast, registers remote Jupyter settings (saving previous values for restore on disconnect), and opens the kernel selector prompt.
- `vscode-extension/src/test/joincode.test.ts`: Node built-in `node:test` suite for Join Code decoding, expiry, formatting, and URI construction.
- `README.md`: Complete prerequisites (Linux + NVIDIA Container Toolkit, Windows WSL2 + Docker Desktop, `cloudflared`), quickstart commands, and security model.

### Rollback & Escape Plan
- Phase 3 is isolated under `vscode-extension/` and `README.md` on branch `feat/phase3-vscode-extension`. Revert cleanly via `git revert` without impacting Phases 1 or 2.

## [0.2.1] - 2026-12-25 (Phase 2 Audit, Hardening & Expanded Unit Tests)

### Fixed
- `daemon/internal/docker/docker.go`: Pass `-e JUPYTER_TOKEN` by name only and supply its value via `cmd.Env` so the session token never appears in `docker run` argv / `ps`.
- `daemon/internal/joincode/joincode.go`: Reject all Unicode whitespace and control characters (`unicode.IsSpace` / `unicode.IsControl`) for full parity with Phase 1 runtime policy.
- `daemon/internal/runner/runner.go`: Skip the 5s `gpud kill` wait immediately when `proc.Signal(syscall.SIGTERM)` returns an error (e.g., on Windows where `SIGTERM` is unsupported).
- `daemon/internal/runner/runner.go`: Validate `--mem` / `--shm` against `^[1-9][0-9]*[bkmg]?$` instead of only checking non-empty.

### Added
- `daemon/internal/runner/runner_test.go`: Unit tests for `ValidateMemoryArg`.
- Expanded `daemon/internal/docker/docker_test.go` (asserts secret token value absent from argv) and `daemon/internal/joincode/joincode_test.go` (control-char token rejection).

## [0.2.0] - 2026-12-25 (Phase 2: Go Host Daemon `gpud`)

### Added
- `daemon/go.mod`: Zero-dependency Go 1.22 module (`github.com/jashndx/GPUBuddy/daemon`).
- `daemon/cmd/gpud/main.go`: Stdlib `flag` CLI exposing `gpud share`, `gpud status`, `gpud kill`, and `gpud version`.
- `daemon/internal/joincode`: Cryptographic 256-bit token & session ID generation, URL-safe `GPUB-<base64url>` encode/decode, HTTPS/localhost validation, expiry check, and unit tests.
- `daemon/internal/ttl`: Human-friendly TTL parser (`1s..7d`, supports `d`/`h`/`m`/`s`), ceiling seconds helper for `AUTO_TTL_SECONDS`, `HH:MM:SS` countdown formatter, and unit tests.
- `daemon/internal/preflight`: Friendly checks for Docker daemon, `nvidia-smi`, NVIDIA Container Toolkit, `cloudflared`, plus CSV GPU metrics parser and unit tests.
- `daemon/internal/docker`: Loopback ephemeral port allocator and hardened `docker run` argument builder (`--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--shm-size`, `--memory`, `--gpus`, `-p 127.0.0.1:<port>:8888`, no `--network=host`, no Docker socket mount) with unit tests.
- `daemon/internal/tunnel`: `cloudflared` quick-tunnel launcher and `https://*.trycloudflare.com` URL extractor with unit tests.
- `daemon/internal/proxy`: In-process `httputil.ReverseProxy` routing Jupyter HTTP/WebSockets and exposing a constant-time token-protected `/gpubuddy/metrics` endpoint over the same tunnel, with `httptest` unit tests.
- `daemon/internal/session`: Atomic `0600` session state persistence (`~/.gpubuddy/session.json`, no token stored at rest) with unit tests.
- `daemon/internal/runner`: Full `share` / `status` / `kill` lifecycle orchestration with live countdown ticker and deterministic cleanup on TTL expiry, `SIGINT`, `SIGTERM`, or `gpud kill`.

### Architectural Decisions
- **Q1 (A):** Stdlib `flag` chosen over Cobra for zero external dependencies and smaller auditable binary.
- **Q2 (A):** Reverse proxy sidecar allows `/gpubuddy/metrics` over the single `cloudflared` tunnel URL.
- **Q3 (A):** `filepath.Join(os.TempDir(), "gpubuddy-"+sessionID)` preserves `/tmp/gpubuddy-<id>` on Linux/WSL2 while working cross-platform on Windows.
- **Q4 (A):** Hard-fail on missing `cloudflared` (with explicit `--no-tunnel` flag for local loopback testing).
- **Q5 (A):** `gpud kill` signals `gpud share` PID with 5s grace wait, then falls back to `docker rm -f` and state cleanup.

### Rollback & Escape Plan
- Phase 2 lives solely under `daemon/` on branch `feat/phase2-daemon`; revert cleanly via `git revert` without impacting Phase 1 (`runtime/`).

## [0.1.1] - 2026-12-25 (Phase 1 Test Suite & Overflow Hardening)

### Added
- `runtime/tests/test_jupyter_server_config.py`: 5 `unittest` suites covering token min-length boundary (`31` vs `32`), invalid/whitespace/control characters without token leakage, port boundaries (`1024`, `8888`, `65535`), defaults, and log-level override.
- `runtime/tests/test_dockerfile_security.py`: 7 static security & packaging tests verifying pinned configurable `BASE_IMAGE`, no `ENV JUPYTER_TOKEN`, token-free `HEALTHCHECK`, non-root `USER`, `tini` entrypoint, least-privilege `COPY --chmod`, allowlist `.dockerignore`, and LF line endings.
- `runtime/tests/test_entrypoint.sh`: 18 offline behavioral unit tests against `runtime/entrypoint.sh` (using mocked `id`) covering root UID `0` refusal, token/TTL/port validation, 64-bit integer overflow cases, JSON log validity, escaping, and token non-leakage.

### Fixed
- `runtime/entrypoint.sh`: Added digit-length guards (`${#TTL_SECONDS} -gt 7` and `${#PORT} -gt 5`) before integer comparisons to prevent 64-bit signed bash arithmetic wrap-around (e.g., `9223372036854775808` wrapping negative).

## [0.1.0] - 2026-12-25 (Phase 1: Isolated GPU Runtime)

### Added
- `runtime/Dockerfile`: Hardened, non-root (`gpubuddy`, parameterized `USER_UID`/`USER_GID=1000`) PyTorch + CUDA runtime container based on configurable `BASE_IMAGE=pytorch/pytorch:2.4.1-cuda12.1-cudnn9-runtime`.
  - Uses `tini` as PID 1 for zombie reaping and clean `SIGTERM`/`SIGINT` signal forwarding.
  - Pins minimal Jupyter dependencies (`jupyter-server==2.14.2`, `ipykernel==6.29.5`, `ipywidgets==8.1.5`, `jupyterlab-widgets==3.0.13`) without full JupyterLab UI bloat.
  - Uses a token-free Python stdlib `HEALTHCHECK` on `127.0.0.1:8888`.
  - Intentionally omits `JUPYTER_TOKEN` from image `ENV` so secrets are never baked into layers.
- `runtime/entrypoint.sh`: Fail-fast startup script with structured JSON logs (`SESSION_ID` correlation ID, never logs `JUPYTER_TOKEN`), root UID refusal, strict `JUPYTER_TOKEN` validation (non-empty, no whitespace/control chars, min 32 chars), strict `AUTO_TTL_SECONDS` validation (defaults to `7200`, rejects `0`/negative/non-numeric/`> 604800`), port range guard (`1024–65535`), `/workspace` writability check, and GNU `timeout --signal=TERM --kill-after=15` wrapping.
- `runtime/jupyter_server_config.py`: Defense-in-depth Jupyter Server config enforcing `allow_root = False`, `allow_unauthenticated_access = False`, token-only `IdentityProvider.token`, `disable_check_xsrf = False`, `trust_xheaders = True` (for `cloudflared`), and `root_dir = "/workspace"`.
- `runtime/.dockerignore`: Allowlist-style context filter preventing accidental secret/source leakage into image layers.
- `runtime/smoke_test.sh`: Automated verification script covering auth/TTL rejection, non-root UID, HTTP `403` vs `200`, token non-leakage in logs, 5-second `AUTO_TTL_SECONDS` auto-exit, and optional `--gpu` CUDA check.
- `.gitattributes` and `.gitignore`: LF line-ending enforcement across OSes and secret/build artifact ignores.
- `ARCHITECTURE_DIAGRAM.mmd` and `ARCHITECTURE_DOCUMENTATION.md`: Phase 1 living architecture documentation.

### Architectural Decisions
- **Q1 (Base Image):** Configurable `ARG BASE_IMAGE=pytorch/pytorch:2.4.1-cuda12.1-cudnn9-runtime` avoids `-devel` image bloat while allowing CUDA tag swaps without editing the Dockerfile.
- **Q2 (Non-root Identity):** Parameterized `USER_UID`/`USER_GID` (default `1000:1000`) ensures clean bind-mount ownership on standard Linux/WSL2 hosts.
- **Q3 (Crash-safe TTL):** Default `AUTO_TTL_SECONDS=7200` (2h) ensures standalone runs are still bounded; `0` is rejected so infinite sessions cannot be started accidentally.
- **Q4 (Token Policy):** Enforcing `>= 32` characters and rejecting whitespace/control chars in both `entrypoint.sh` and `jupyter_server_config.py` provides defense-in-depth even if the entrypoint is overridden.
- **Q5 (Minimal Packages):** Headless `jupyter-server` + `ipykernel` + widget support keeps image size and attack surface minimal for VS Code remote kernel usage.

### Rollback & Escape Plan
- **Rollback:** Phase 1 is purely additive under `runtime/`. To revert a breaking base image update, pass `--build-arg BASE_IMAGE=<previous-known-good-tag-or-digest>` or `git revert` the Phase 1 commit.
- **Forward-fix:** Pin `BASE_IMAGE` to an immutable `@sha256:...` digest after the first green GPU smoke test on target hardware.
