# GPUBuddy Architecture Documentation

## Overview
GPUBuddy lets a host lend an isolated GPU session with a TTL timer and a Join Code so a collaborator can connect directly from VS Code like a Colab/Kaggle kernel.

The repository is built in 3 phases:
1. **Phase 1 (`runtime/`) — Completed:** Sandboxed non-root CUDA + Jupyter Server Docker runtime with crash-safe TTL and strict token auth.
2. **Phase 2 (`daemon/`) — Completed:** Go CLI (`gpud`) managing Docker lifecycle, `cloudflared` tunnel, Join Codes, and token-protected GPU metrics proxy.
3. **Phase 3 (`vscode-extension/`) — Completed:** TypeScript VS Code extension connecting via Join Code, pinging `/api/status`, registering remote Jupyter settings, and showing a live status bar countdown.

See [ARCHITECTURE_DIAGRAM.mmd](file:///d:/Strawberries/GPUBuddy/ARCHITECTURE_DIAGRAM.mmd) for the live system diagram.

---

## Phase 1: Isolated GPU Runtime (`runtime/`)

### Files
- [Dockerfile](file:///d:/Strawberries/GPUBuddy/runtime/Dockerfile) — Multi-arg runtime image built on `pytorch/pytorch:2.4.1-cuda12.1-cudnn9-runtime`.
- [entrypoint.sh](file:///d:/Strawberries/GPUBuddy/runtime/entrypoint.sh) — Fail-fast validation, structured JSON logging, signal forwarding, and GNU `timeout` wrapper.
- [jupyter_server_config.py](file:///d:/Strawberries/GPUBuddy/runtime/jupyter_server_config.py) — Hardened Jupyter Server configuration enforcing token-only auth and non-root execution.
- [.dockerignore](file:///d:/Strawberries/GPUBuddy/runtime/.dockerignore) — Allowlist context filter (`Dockerfile`, `entrypoint.sh`, `jupyter_server_config.py` only).
- [smoke_test.sh](file:///d:/Strawberries/GPUBuddy/runtime/smoke_test.sh) — Automated container verification suite.

### Environment Variable Contract

| Variable | Required | Default | Validation / Policy |
|---|---|---|---|
| `JUPYTER_TOKEN` | **Yes** | *(none)* | Non-empty, `>= 32` chars, no whitespace or control characters. Never baked into image `ENV` and never logged. |
| `AUTO_TTL_SECONDS` | No | `7200` | Positive integer (`1..604800`, max 7 days). Rejects `0`, negatives, and non-numeric strings. |
| `JUPYTER_PORT` | No | `8888` | Integer between `1024` and `65535`. |
| `SESSION_ID` | No | `unassigned` | Correlation ID emitted in structured JSON logs. |
| `JUPYTER_LOG_LEVEL` | No | `INFO` | Passed to `c.ServerApp.log_level`. |

### Structured Log Events & Error Taxonomy

All logs emitted by `entrypoint.sh` are single-line JSON with fields: `ts`, `level`, `event`, `session_id`, `msg`.

| Event | Level | Exit Code | Meaning |
|---|---|---|---|
| `runtime.root_forbidden` | `error` | `64` | Container started as UID `0`. |
| `runtime.token_missing` | `error` | `64` | `JUPYTER_TOKEN` unset or empty. |
| `runtime.token_too_short` | `error` | `64` | `JUPYTER_TOKEN` shorter than `32` chars. |
| `runtime.token_invalid_chars` | `error` | `64` | `JUPYTER_TOKEN` contains whitespace/control chars. |
| `runtime.ttl_invalid` | `error` | `64` | `AUTO_TTL_SECONDS` is not a positive integer. |
| `runtime.ttl_out_of_range` | `error` | `64` | `AUTO_TTL_SECONDS` exceeds `604800` (7 days). |
| `runtime.port_invalid` | `error` | `64` | `JUPYTER_PORT` outside `1024..65535`. |
| `runtime.workspace_missing` | `error` | `64` | `/workspace` directory does not exist. |
| `runtime.workspace_readonly` | `warn` | *(continues)* | `/workspace` not writable by current UID/GID. |
| `runtime.starting` | `info` | *(continues)* | All guards passed; starting `jupyter-server`. |
| `runtime.signal_received` | `info` | *(forwarding)* | Received `SIGTERM` or `SIGINT`. |
| `runtime.stopped` | `info` | `0` | Clean shutdown. |
| `runtime.ttl_expired` | `warn` | `124` | `AUTO_TTL_SECONDS` elapsed; graceful `SIGTERM` shutdown. |
| `runtime.ttl_force_killed` | `warn` | `137` | `AUTO_TTL_SECONDS` elapsed; force-killed after 15s grace period. |
| `runtime.exited_error` | `error` | `*` | Unexpected non-zero exit from `jupyter-server`. |

### Security Hardening Summary
- Runs permanently as non-root `USER 1000:1000` (`gpubuddy`); `allow_root = False`.
- Compatible with `--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--shm-size=2g`, and optional `--read-only` (with `tmpfs` mounts on `/tmp`, `/home/gpubuddy/.local/share/jupyter`, `/home/gpubuddy/.jupyter`).
- Container binds `0.0.0.0:8888` internally; host daemon publishes **only** to `127.0.0.1:<random-port>`.
- `JUPYTER_TOKEN` is enforced in both `entrypoint.sh` and `jupyter_server_config.py` and never exposed via CLI flags, `HEALTHCHECK`, or logs.
- No Docker socket mount, no `--network=host`, no `sudo`/`su`, no SSH daemon.
