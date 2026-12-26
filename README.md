# GPUBuddy

**TeamViewer for GPUs** — lend an isolated, TTL-bounded GPU session with a single Join Code, and let a collaborator connect straight from VS Code like a Colab/Kaggle kernel.

## Architecture

GPUBuddy is split into three focused components:

- **`runtime/`** — Hardened, non-root PyTorch + CUDA + `jupyter-server` Docker runtime with `tini` PID 1, strict `JUPYTER_TOKEN` enforcement, and a crash-safe `AUTO_TTL_SECONDS` timeout wrapper.
- **`daemon/`** — Zero-dependency Go host CLI (`gpud`) that verifies Docker/GPU, launches the sandboxed container, proxies `/gpubuddy/metrics` alongside Jupyter HTTP/WebSockets, spawns a `cloudflared` quick tunnel, prints a `GPUB-...` Join Code with a live countdown, and guarantees cleanup on TTL expiry / `Ctrl+C` / `SIGTERM` / `gpud kill`.
- **`vscode-extension/`** — TypeScript VS Code extension providing **GPUBuddy: Connect with Code**, **GPUBuddy: Disconnect**, live status bar countdown (`⚡ RTX 4060 • 01:58 left`) with 5-minute warning, and automatic remote Jupyter server registration.

See [GUIDE.md](GUIDE.md) for the step-by-step user guide, or [ARCHITECTURE_DIAGRAM.mmd](ARCHITECTURE_DIAGRAM.mmd) and [ARCHITECTURE_DOCUMENTATION.md](ARCHITECTURE_DOCUMENTATION.md) for the full diagram and contract.

---

## Prerequisites

### Linux Host
- Docker Engine (`docker`)
- NVIDIA GPU drivers (`nvidia-smi`) + [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html)
- [cloudflared](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/)
- Go `1.22+` (to build `gpud`)

### Windows Host (WSL2)
- Windows 10/11 with **WSL2** enabled
- **Docker Desktop** with WSL2 backend and NVIDIA GPU integration enabled
- Up-to-date Windows NVIDIA driver (WSL2 CUDA support)
- `cloudflared` installed in PATH (Windows or inside WSL2)
- Go `1.22+` (to build `gpud`)

### Collaborator (Client)
- VS Code `1.85+` with the official **Jupyter** extension (`ms-toolsai.jupyter`)
- Node.js `20+` (to compile the extension from source)

---

## Quickstart

### 1. Build the Isolated GPU Runtime (`runtime/`)
```bash
docker build -t gpubuddy-runtime:dev runtime/
```

Verify runtime security & TTL behavior:
```bash
bash runtime/smoke_test.sh gpubuddy-runtime:dev
# On a GPU host:
bash runtime/smoke_test.sh gpubuddy-runtime:dev --gpu
```

### 2. Build and Run the Host Daemon / GUI (`daemon/`)
```bash
cd daemon
go build -o gpud ./cmd/gpud
go test -v -race ./...

# Easiest: launch the clean local Host GUI (or just double-click gpud.exe on Windows!)
./gpud ui

# Or use the CLI directly:
./gpud share --ttl 2h --gpu 0 --mem 16g --shm 2g

# Add --wipe to delete the temporary workspace on exit
./gpud share --ttl 1h --gpu 0 --wipe

# From another terminal:
./gpud status
./gpud kill
```

Copy the printed **`GPUB-...`** Join Code and send it to your collaborator.

### 3. Connect from VS Code (`vscode-extension/`)
```bash
cd vscode-extension
npm install
npm run compile
npm test
```

Press `F5` in VS Code inside `vscode-extension/` (or package with `vsce`), then:
1. Run Command Palette → **`GPUBuddy: Connect with Code`**.
2. Paste the `GPUB-...` Join Code.
3. Wait for the live `/api/status` check to pass.
4. Pick the remote kernel from any `.ipynb` notebook.
5. Watch the status bar countdown (warns at 5 minutes remaining). Run **`GPUBuddy: Disconnect`** to clean up Jupyter settings.

---

## Security Model

- **Zero exposed host ports:** Container binds `0.0.0.0:8888` internally; host publishes **only** to `127.0.0.1:<random-port>`. External access goes exclusively through a temporary `cloudflared` HTTPS quick tunnel.
- **Strong auth everywhere:** `gpud` generates a 256-bit cryptographically random token (`crypto/rand`). Both `entrypoint.sh` and `jupyter_server_config.py` refuse to start without a valid `>= 32`-char token and never log or bake it into image layers. `gpud` passes `JUPYTER_TOKEN` via `cmd.Env` so it never appears in `docker run` argv/`ps`.
- **Least-privilege containers:** Runs permanently as non-root `UID 1000` (`gpubuddy`), `allow_root = False`, `--cap-drop=ALL`, `--security-opt=no-new-privileges`, no `--network=host`, and no Docker socket mount.
- **Crash-safe TTL:** Even if the host daemon crashes, GNU `timeout --signal=TERM --kill-after=15` inside the container terminates `jupyter-server` when `AUTO_TTL_SECONDS` expires.
- **Protected GPU metrics:** `/gpubuddy/metrics` uses constant-time token comparison (`crypto/subtle.ConstantTimeCompare`) and per-client rate limiting (`20 req / 10s`). Currently exposed for host/API monitoring; the VS Code status bar shows GPU name and countdown.
- **Cloudflare Quick Tunnel caveats:** Free `trycloudflare.com` quick tunnels have no uptime SLA, cap concurrent traffic at 200 in-flight requests (returning HTTP `429` above that), and do not support SSE (WebSockets work normally for Jupyter kernels).
- **Workspace safety:** Host temp workspace (`<tmp>/gpubuddy-<session-id>`) is preserved by default unless `--wipe` is explicitly passed. On Linux hosts where UID ≠ `1000`, `gpud` automatically matches `--user` to the host UID:GID so `/workspace` stays writable without relaxing permissions.
- **No secrets at rest:** `~/.gpubuddy/session.json` is written atomically with mode `0600` and does **not** store the session token.

---

## Verified Status (`v0.5.0-alpha`)

| Area | Status | Notes |
|---|---|---|
| **Phase 1: Runtime unit & security tests** | **Passed** | `13/13` Python tests, `18/18` `entrypoint.sh` tests (incl. 64-bit overflow & non-root guards) |
| **Phase 1: Live Docker smoke & stress tests** | **Passed (CPU)** | `12/12` smoke tests + `7/7` stress tests (`CapEff=0`, `NoNewPrivs=1`, 200-req flood, 128 MB `/dev/shm`, OOM exit `137`, TTL exit `124`, live `!pip install` → immediate `import`) |
| **Phase 2: `gpud` Go daemon** | **Passed** | `go vet ./...`, `8/8` test packages, `gpud.exe` built (`Go 1.27.5`), live `cloudflared` HTTPS quick tunnel + auto-TTL removal verified |
| **Phase 3: VS Code extension** | **Passed** | `tsc --strict` (`0` errors), `9/9` unit tests, `SecretStorage` persistence across restart, direct `node:tls` ping, **loopback TCP→TLS bridge** verified live with `ms-toolsai.jupyter` |
| **Full End-to-End (CPU + `cloudflared` + VS Code)** | **Passed** | Executed notebooks live over real `https://*.trycloudflare.com` TLS tunnel |
| **Real NVIDIA CUDA (`--gpu` + `nvidia-smi` VRAM release)** | **Pending GPU hardware** | Ready to run via `bash runtime/smoke_test.sh gpubuddy-runtime:dev --gpu` & `./gpud share --ttl 10m --gpu 0` |

> **Tip:** To test the full CPU + `cloudflared` + VS Code flow without a GPU, pass `--no-gpu` to `gpud share`.

---

## License
MIT — see [LICENSE](LICENSE).
