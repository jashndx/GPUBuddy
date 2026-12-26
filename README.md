<p align="center">
  <img src="assets/logo.png" alt="GPUBuddy logo" width="140" />
</p>

# GPUBuddy

Lend an isolated Docker GPU session with a TTL and a Join Code, so someone else can attach to it directly from VS Code.

Full setup instructions live in [GUIDE.md](GUIDE.md). Prebuilt binaries and the VS Code extension are on the [Releases page](https://github.com/jashndx/GPUBuddy/releases).

## How it is structured

The repo has three parts:

- `runtime/`: a non-root Docker image running CUDA, PyTorch, and `jupyter-server` under `tini`, with a `timeout` fallback driven by `AUTO_TTL_SECONDS`.
- `daemon/`: a zero-dependency Go binary (`gpud`) with a CLI and an embedded local web UI (`gpud ui`). It checks host prerequisites, launches the container, runs a reverse proxy with a rate-limited `/gpubuddy/metrics` endpoint, opens a `cloudflared` quick tunnel, and prints a `GPUB-...` Join Code.
- `vscode-extension/`: a TypeScript extension for VS Code that decodes Join Codes, verifies `/api/status`, shows a status bar countdown with a 5-minute warning, and proxies remote HTTPS tunnels over a loopback TLS bridge so `ms-toolsai.jupyter` connects reliably.

For architecture details, see [ARCHITECTURE_DIAGRAM.mmd](ARCHITECTURE_DIAGRAM.mmd) and [ARCHITECTURE_DOCUMENTATION.md](ARCHITECTURE_DOCUMENTATION.md).

## Quickstart

### Host

Requirements: Docker (Engine on Linux, or Desktop with WSL2 on Windows), `cloudflared`, and Go 1.22+ if building from source. For GPU sharing, add NVIDIA drivers and the NVIDIA Container Toolkit.

```bash
# Build the runtime image (use --build-arg BASE_IMAGE=python:3.11-slim for CPU-only testing)
docker build -t gpubuddy-runtime:dev runtime/

# Build gpud (or download a prebuilt binary from Releases)
cd daemon
go build -o gpud ./cmd/gpud

# Open the local Host GUI (on Windows you can also double-click gpud.exe)
./gpud ui

# Or start a session from the CLI
./gpud share --ttl 2h --gpu 0 --mem 16g --shm 2g
./gpud share --no-gpu --ttl 30m --mem 2g --shm 512m   # CPU-only test
```

Stop a session with the UI button, `Ctrl+C`, or `./gpud kill`. By default the host workspace folder is kept on disk; pass `--wipe` to remove it on exit.

### Collaborator

Requirements: VS Code 1.85+ and the Microsoft Jupyter extension (`ms-toolsai.jupyter`).

```bash
code --install-extension gpubuddy-vscode-0.5.0.vsix
```

Then run **GPUBuddy: Connect with Code** from the Command Palette, paste the Join Code, and select **Existing Jupyter Server...** in any `.ipynb` notebook using the URI copied to your clipboard. Run **GPUBuddy: Disconnect** (or click the status bar countdown) when finished.

## Design notes

- **Zero external Go dependencies**: `gpud` uses only the Go standard library (`flag`, `net/http/httputil`, `embed`, `crypto/rand`, `crypto/subtle`). It builds quickly, keeps the binary small, and minimizes supply-chain surface.
- **`tini` plus `timeout` inside the container**: `tini` reaps zombie processes from Python kernels and forwards signals cleanly, while GNU `timeout` guarantees the container shuts down after `AUTO_TTL_SECONDS` even if `gpud` is killed or crashes.
- **Pre-created user `site-packages`**: Python skips adding `~/.local/lib/pythonX.Y/site-packages` to `sys.path` if it does not exist at kernel startup. Creating it at image build time lets `!pip install` work in a running notebook without a restart.
- **Loopback TCP-to-TLS bridge in VS Code**: Electron's `@vscode/proxy-agent` and `node-fetch` stalled when connecting directly to `trycloudflare.com` on Windows. Forwarding through a local `127.0.0.1` bridge over `node:tls` (with strict certificate verification and `Host`/`Origin` rewriting) keeps traffic encrypted while working around the proxy issue.

## Security model

- **No open host ports**: the container listens on `0.0.0.0:8888` internally and is published only to `127.0.0.1:<random-port>`. External traffic arrives through a temporary `cloudflared` HTTPS quick tunnel.
- **Token auth everywhere**: `gpud` generates a 256-bit random token and passes it via `cmd.Env` so it does not appear in process arguments. Both `entrypoint.sh` and `jupyter_server_config.py` refuse to start without a valid token of at least 32 characters and never log it.
- **Least-privilege container**: runs as non-root UID 1000 (`allow_root = False`), with `--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--pids-limit=512`, no `--network=host`, and no Docker socket mount. Browser terminals are disabled by default (`GPUBUDDY_ENABLE_TERMINALS=1` to opt in).
- **Crash-safe TTL**: even if `gpud` dies unexpectedly, GNU `timeout` inside the container terminates `jupyter-server` when `AUTO_TTL_SECONDS` expires.
- **Protected metrics and UI**: `/gpubuddy/metrics` checks the token in constant time and rate-limits at 20 requests per 10 seconds. The local Host GUI binds only to `127.0.0.1` and requires a random session cookie plus a CSRF header.
- **No tokens at rest on the host**: `~/.gpubuddy/session.json` is written with mode `0600` and omits the session token. The VS Code extension stores the token in `SecretStorage`.
- **Cloudflare Quick Tunnel limits**: free `trycloudflare.com` tunnels have no uptime SLA, cap concurrent traffic at 200 in-flight requests, and do not support SSE (WebSockets work normally for Jupyter kernels).

## Verification

| Area | Status | Details |
|---|---|---|
| Runtime unit tests | Passed | 13/13 Python, 18/18 `entrypoint.sh` checks |
| Container smoke and stress tests (CPU) | Passed | 12/12 smoke, 7/7 stress (`CapEff=0`, `NoNewPrivs=1`, OOM exit `137`, TTL exit `124`, 200-request auth load, `/dev/shm` IPC, `!pip install` without restart) |
| Go daemon and Host GUI | Passed | `go vet` clean, 9/9 test packages passing |
| VS Code extension | Passed | Strict `tsc` clean, 9/9 unit tests passing |
| End-to-end on CPU | Passed | Host GUI -> Docker -> reverse proxy -> `cloudflared` HTTPS tunnel -> installed VSIX -> notebook execution in VS Code |
| Physical NVIDIA GPU (`--gpu`) | Pending hardware | Ready to test with `bash runtime/smoke_test.sh gpubuddy-runtime:dev --gpu` and `./gpud share --ttl 10m --gpu 0` |

## Contributing

Contributions and bug reports are welcome. A few areas that would be especially useful right now:

- **Testing on a real NVIDIA GPU**: running `bash runtime/smoke_test.sh gpubuddy-runtime:dev --gpu` and a short `./gpud share --ttl 10m --gpu 0` session, then reporting results (including `nvidia-smi` VRAM release after shutdown).
- **Named Cloudflare tunnels or Tailscale support**: optional alternatives to ephemeral `trycloudflare.com` quick tunnels.
- **Packaging and distribution**: publishing the runtime image to GHCR, adding macOS builds, or listing the extension on Open VSX and the VS Code Marketplace.
- **Small UX fixes**: surfacing `/gpubuddy/metrics` inside the VS Code status bar tooltip and improving DNS propagation retry behavior on fresh quick tunnels.

Please use branch prefixes `feat/`, `fix/`, or `chore/`, run the relevant tests before opening a pull request, and update `CHANGELOG.md` for user-facing changes.

## License

MIT. See [LICENSE](LICENSE).
