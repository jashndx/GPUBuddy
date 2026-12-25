#!/usr/bin/env bash
# Smoke test suite for GPUBuddy Phase 1 isolated GPU runtime.
# Usage:
#   bash runtime/smoke_test.sh [image-tag] [--gpu]

set -euo pipefail

IMAGE="${1:-gpubuddy-runtime:dev}"
TEST_GPU=0
if [[ "${2:-}" == "--gpu" ]]; then
    TEST_GPU=1
fi

VALID_TOKEN="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
HOST_PORT=18888
CONTAINER_NAME="gpubuddy-smoke-$$"
TMP_WS="$(mktemp -d)"
TMP_WS_DOCKER="${TMP_WS}"
if command -v cygpath >/dev/null 2>&1; then
    TMP_WS_DOCKER="$(cygpath -w "${TMP_WS}")"
fi

# Support both Linux (python3) and Windows Git Bash (python).
if command -v python3 >/dev/null 2>&1 && python3 -c "import sys" >/dev/null 2>&1; then
    PY=python3
elif command -v python >/dev/null 2>&1 && python -c "import sys" >/dev/null 2>&1; then
    PY=python
else
    echo "[FAIL] python3 or python is required to run smoke_test.sh" >&2
    exit 1
fi

cleanup() {
    docker rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
    rm -rf "${TMP_WS}"
}
trap cleanup EXIT

pass() { printf '[PASS] %s\n' "$1"; }
fail() { printf '[FAIL] %s\n' "$1" >&2; exit 1; }

expect_exit_nonzero() {
    local name="$1"
    shift
    if docker run --rm "$@" "${IMAGE}" >/dev/null 2>&1; then
        fail "${name} (expected non-zero exit)"
    else
        pass "${name}"
    fi
}

echo "=== GPUBuddy Phase 1 Runtime Smoke Tests (${IMAGE}) ==="

# 1. Token validation guards
expect_exit_nonzero "Missing JUPYTER_TOKEN rejected" -e AUTO_TTL_SECONDS=30
expect_exit_nonzero "Short JUPYTER_TOKEN (<32 chars) rejected" -e JUPYTER_TOKEN="short-token" -e AUTO_TTL_SECONDS=30
expect_exit_nonzero "Whitespace in JUPYTER_TOKEN rejected" -e JUPYTER_TOKEN="0123456789abcdef 0123456789abcdef" -e AUTO_TTL_SECONDS=30

# 2. TTL validation guards
expect_exit_nonzero "AUTO_TTL_SECONDS=0 rejected" -e JUPYTER_TOKEN="${VALID_TOKEN}" -e AUTO_TTL_SECONDS=0
expect_exit_nonzero "Negative AUTO_TTL_SECONDS rejected" -e JUPYTER_TOKEN="${VALID_TOKEN}" -e AUTO_TTL_SECONDS=-10
expect_exit_nonzero "Non-numeric AUTO_TTL_SECONDS rejected" -e JUPYTER_TOKEN="${VALID_TOKEN}" -e AUTO_TTL_SECONDS=abc
expect_exit_nonzero "Excessive AUTO_TTL_SECONDS rejected" -e JUPYTER_TOKEN="${VALID_TOKEN}" -e AUTO_TTL_SECONDS=9999999

# 3. Non-root user check
uid="$(docker run --rm --entrypoint id "${IMAGE}" -u)"
if [[ "${uid}" -eq 0 ]]; then
    fail "Container runs as root (UID 0)"
fi
pass "Container runs as non-root UID ${uid}"

# 4. Hardened startup + auth enforcement (matching Phase 2 flags)
docker run -d --name "${CONTAINER_NAME}" \
    --cap-drop=ALL \
    --security-opt=no-new-privileges \
    --shm-size=2g \
    --memory=4g \
    -p "127.0.0.1:${HOST_PORT}:8888" \
    -v "${TMP_WS_DOCKER}:/workspace" \
    -e JUPYTER_TOKEN="${VALID_TOKEN}" \
    -e AUTO_TTL_SECONDS=30 \
    -e SESSION_ID="smoke-auth" \
    "${IMAGE}" >/dev/null

# Wait briefly for jupyter-server to listen
for _ in $(seq 1 30); do
    if "${PY}" -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:${HOST_PORT}/api/status?token=${VALID_TOKEN}', timeout=2)" >/dev/null 2>&1; then
        break
    fi
    sleep 1
done

unauth_code="$("${PY}" -c "import urllib.request, urllib.error
try:
    r = urllib.request.urlopen('http://127.0.0.1:${HOST_PORT}/api/status', timeout=3)
    print(r.status)
except urllib.error.HTTPError as e:
    print(e.code)")"
[[ "${unauth_code}" == "403" ]] || fail "Unauthenticated /api/status returned ${unauth_code} (expected 403)"
pass "Unauthenticated /api/status returns 403"

auth_code="$("${PY}" -c "import urllib.request
r = urllib.request.urlopen('http://127.0.0.1:${HOST_PORT}/api/status?token=${VALID_TOKEN}', timeout=3)
print(r.status)")"
[[ "${auth_code}" == "200" ]] || fail "Authenticated /api/status returned ${auth_code} (expected 200)"
pass "Authenticated /api/status returns 200"

# Ensure token is never printed in container logs
if docker logs "${CONTAINER_NAME}" 2>&1 | grep -q "${VALID_TOKEN}"; then
    fail "JUPYTER_TOKEN leaked into container logs!"
fi
pass "JUPYTER_TOKEN is not leaked in container logs"

docker rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true

# 5. Crash-safe AUTO_TTL_SECONDS auto-termination test
docker run -d --name "${CONTAINER_NAME}" \
    --cap-drop=ALL \
    --security-opt=no-new-privileges \
    -e JUPYTER_TOKEN="${VALID_TOKEN}" \
    -e AUTO_TTL_SECONDS=5 \
    -e SESSION_ID="smoke-ttl" \
    "${IMAGE}" >/dev/null

stopped=0
for _ in $(seq 1 25); do
    running="$(docker inspect -f '{{.State.Running}}' "${CONTAINER_NAME}" 2>/dev/null || echo false)"
    if [[ "${running}" == "false" ]]; then
        stopped=1
        break
    fi
    sleep 1
done
[[ "${stopped}" -eq 1 ]] || fail "Container did not auto-stop after AUTO_TTL_SECONDS=5"
exit_code="$(docker inspect -f '{{.State.ExitCode}}' "${CONTAINER_NAME}")"
pass "AUTO_TTL_SECONDS auto-stopped container (exit code ${exit_code})"

docker rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true

# 6. Optional CUDA GPU check
if [[ "${TEST_GPU}" -eq 1 ]]; then
    cuda_ok="$(docker run --rm --gpus device=0 --entrypoint python "${IMAGE}" -c "import torch; print(torch.cuda.is_available())")"
    [[ "${cuda_ok}" == "True" ]] || fail "torch.cuda.is_available() returned ${cuda_ok}"
    pass "CUDA GPU passthrough verified (torch.cuda.is_available() == True)"
fi

echo "=== All Phase 1 smoke tests passed! ==="
