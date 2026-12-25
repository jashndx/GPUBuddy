#!/usr/bin/env bash
# GPUBuddy isolated runtime entrypoint.
# Enforces non-root execution, strict JUPYTER_TOKEN validation, and crash-safe
# AUTO_TTL_SECONDS wrapping via GNU `timeout`.

set -euo pipefail

readonly EX_USAGE=64
readonly MAX_TTL_SECONDS=604800   # 7 days hard cap
readonly DEFAULT_TTL_SECONDS=7200 # 2 hours (matches Phase 2 `gpud share --ttl 2h`)
readonly MIN_TOKEN_LENGTH=32      # Matches Q4 Option A (256-bit tokens are 43-64 chars)
readonly GRACE_KILL_SECONDS=15

SESSION_ID="${SESSION_ID:-unassigned}"

# Structured JSON logger to stdout/stderr. Never log secrets such as JUPYTER_TOKEN.
log_json() {
    local level="$1"
    local event="$2"
    local msg="$3"
    local ts
    ts="$(date -u +"%Y-%m-%dT%H:%M:%SZ")"
    # Escape backslashes and double quotes in msg/session_id to guarantee valid JSON.
    local safe_msg="${msg//\\/\\\\}"
    safe_msg="${safe_msg//\"/\\\"}"
    local safe_sid="${SESSION_ID//\\/\\\\}"
    safe_sid="${safe_sid//\"/\\\"}"
    printf '{"ts":"%s","level":"%s","event":"%s","session_id":"%s","msg":"%s"}\n' \
        "${ts}" "${level}" "${event}" "${safe_sid}" "${safe_msg}"
}

# 1. Refuse to run as root (defense-in-depth alongside Dockerfile USER and allow_root=False)
if [[ "$(id -u)" -eq 0 ]]; then
    log_json "error" "runtime.root_forbidden" "Container must not run as root (UID 0)." >&2
    exit "${EX_USAGE}"
fi

# 2. Validate JUPYTER_TOKEN (required, non-empty, no whitespace/control chars, >= 32 chars)
# Never print the token value in any error or log message.
if [[ -z "${JUPYTER_TOKEN:-}" ]]; then
    log_json "error" "runtime.token_missing" "JUPYTER_TOKEN environment variable is required and cannot be empty." >&2
    exit "${EX_USAGE}"
fi

if [[ "${#JUPYTER_TOKEN}" -lt "${MIN_TOKEN_LENGTH}" ]]; then
    log_json "error" "runtime.token_too_short" "JUPYTER_TOKEN must be at least ${MIN_TOKEN_LENGTH} characters." >&2
    exit "${EX_USAGE}"
fi

if [[ "${JUPYTER_TOKEN}" =~ [[:space:][:cntrl:]] ]]; then
    log_json "error" "runtime.token_invalid_chars" "JUPYTER_TOKEN must not contain whitespace or control characters." >&2
    exit "${EX_USAGE}"
fi

# 3. Validate AUTO_TTL_SECONDS (defaults to 7200s; rejects 0, negative, non-numeric, or > 7 days)
TTL_SECONDS="${AUTO_TTL_SECONDS:-${DEFAULT_TTL_SECONDS}}"
if [[ ! "${TTL_SECONDS}" =~ ^[1-9][0-9]*$ ]]; then
    log_json "error" "runtime.ttl_invalid" "AUTO_TTL_SECONDS must be a positive integer (got invalid value)." >&2
    exit "${EX_USAGE}"
fi

if [[ "${#TTL_SECONDS}" -gt 7 ]] || [[ "${TTL_SECONDS}" -gt "${MAX_TTL_SECONDS}" ]]; then
    log_json "error" "runtime.ttl_out_of_range" "AUTO_TTL_SECONDS exceeds maximum allowed value of ${MAX_TTL_SECONDS} seconds." >&2
    exit "${EX_USAGE}"
fi

# 4. Validate JUPYTER_PORT (unprivileged port range 1024-65535)
PORT="${JUPYTER_PORT:-8888}"
if [[ ! "${PORT}" =~ ^[1-9][0-9]*$ ]] || [[ "${#PORT}" -gt 5 ]] || [[ "${PORT}" -lt 1024 ]] || [[ "${PORT}" -gt 65535 ]]; then
    log_json "error" "runtime.port_invalid" "JUPYTER_PORT must be an integer between 1024 and 65535." >&2
    exit "${EX_USAGE}"
fi
export JUPYTER_PORT="${PORT}"

# 5. Verify /workspace exists and is writable by the non-root user
if [[ ! -d "/workspace" ]]; then
    log_json "error" "runtime.workspace_missing" "/workspace directory does not exist." >&2
    exit "${EX_USAGE}"
fi

if [[ ! -w "/workspace" ]]; then
    log_json "warn" "runtime.workspace_readonly" "/workspace is not writable by UID $(id -u):GID $(id -g); saving notebooks may fail." >&2
fi

log_json "info" "runtime.starting" "Starting jupyter-server on 0.0.0.0:${PORT} as UID $(id -u):GID $(id -g) with AUTO_TTL_SECONDS=${TTL_SECONDS}."

# Forward TERM/INT cleanly to the timeout/jupyter child process.
child_pid=""
forward_signal() {
    local sig="$1"
    log_json "info" "runtime.signal_received" "Received ${sig}; shutting down jupyter-server."
    if [[ -n "${child_pid}" ]]; then
        kill "-${sig}" "${child_pid}" 2>/dev/null || true
    fi
}
trap 'forward_signal TERM' TERM
trap 'forward_signal INT' INT

# Start jupyter-server under GNU timeout as a crash-safe TTL fallback.
timeout --signal=TERM --kill-after="${GRACE_KILL_SECONDS}" "${TTL_SECONDS}" \
    jupyter server --config=/etc/gpubuddy/jupyter_server_config.py &
child_pid=$!

set +e
wait "${child_pid}"
exit_code=$?
set -e

case "${exit_code}" in
    0)
        log_json "info" "runtime.stopped" "jupyter-server exited cleanly."
        ;;
    124)
        log_json "warn" "runtime.ttl_expired" "AUTO_TTL_SECONDS (${TTL_SECONDS}s) reached; jupyter-server terminated gracefully."
        ;;
    137)
        log_json "warn" "runtime.ttl_force_killed" "AUTO_TTL_SECONDS (${TTL_SECONDS}s) reached; jupyter-server force-killed after ${GRACE_KILL_SECONDS}s grace period."
        ;;
    *)
        log_json "error" "runtime.exited_error" "jupyter-server exited with status ${exit_code}." >&2
        ;;
esac

exit "${exit_code}"
