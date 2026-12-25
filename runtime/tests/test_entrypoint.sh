#!/usr/bin/env bash
# Offline unit tests for runtime/entrypoint.sh (does NOT require Docker).
# Exercises root check, JUPYTER_TOKEN, AUTO_TTL_SECONDS (incl. integer overflow),
# JUPYTER_PORT, JSON log validity, and token non-leakage.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENTRYPOINT="${SCRIPT_DIR}/../entrypoint.sh"
MOCK_BIN="$(mktemp -d)"
trap 'rm -rf "${MOCK_BIN}"' EXIT

VALID_TOKEN="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

passed=0
failed=0

pass() {
    printf '[PASS] %s\n' "$1"
    passed=$((passed + 1))
}

fail() {
    printf '[FAIL] %s\n' "$1" >&2
    failed=$((failed + 1))
}

make_mock_id() {
    local uid="$1"
    cat > "${MOCK_BIN}/id" <<EOF
#!/usr/bin/env bash
if [[ "\${1:-}" == "-u" ]]; then echo "${uid}"; else echo "1000"; fi
EOF
    chmod +x "${MOCK_BIN}/id"
}

assert_json_line() {
    local text="$1"
    local expected_event="$2"
    if python - "$text" "$expected_event" <<'PY'
import json, sys
raw, expected = sys.argv[1], sys.argv[2]
lines = [l for l in raw.splitlines() if l.strip()]
assert lines, f"No log output (expected {expected})"
obj = json.loads(lines[0])
for key in ("ts", "level", "event", "session_id", "msg"):
    assert key in obj, f"Missing key {key} in {obj}"
assert obj["event"] == expected, f"Expected event {expected}, got {obj['event']}"
PY
    then
        return 0
    else
        return 1
    fi
}

run_case() {
    local name="$1"
    local expected_rc="$2"
    local expected_event="$3"
    local mock_uid="$4"
    shift 4

    make_mock_id "${mock_uid}"
    local out rc
    set +e
    out="$(env -i PATH="${MOCK_BIN}:/usr/bin:/bin" "$@" bash "${ENTRYPOINT}" 2>&1)"
    rc=$?
    set -e

    if [[ "${rc}" -ne "${expected_rc}" ]]; then
        fail "${name} (expected rc=${expected_rc}, got rc=${rc}; out=${out})"
        return
    fi
    if ! assert_json_line "${out}" "${expected_event}"; then
        fail "${name} (bad JSON or event; expected=${expected_event}; out=${out})"
        return
    fi
    if [[ -n "${VALID_TOKEN}" ]] && [[ "${out}" == *"${VALID_TOKEN}"* ]]; then
        fail "${name} (TOKEN LEAKED in output!)"
        return
    fi
    pass "${name}"
}

echo "=== GPUBuddy Phase 1 entrypoint.sh Unit Tests ==="

# 1. Root execution forbidden
run_case "Root UID 0 rejected" 64 "runtime.root_forbidden" 0 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=60

# 2. Token validation guards
run_case "Missing JUPYTER_TOKEN rejected" 64 "runtime.token_missing" 1000 \
    AUTO_TTL_SECONDS=60
run_case "Empty JUPYTER_TOKEN rejected" 64 "runtime.token_missing" 1000 \
    JUPYTER_TOKEN="" AUTO_TTL_SECONDS=60
run_case "31-char JUPYTER_TOKEN rejected" 64 "runtime.token_too_short" 1000 \
    JUPYTER_TOKEN="xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" AUTO_TTL_SECONDS=60
run_case "Whitespace in JUPYTER_TOKEN rejected" 64 "runtime.token_invalid_chars" 1000 \
    JUPYTER_TOKEN="0123456789abcdef 0123456789abcdef" AUTO_TTL_SECONDS=60
run_case "Newline in JUPYTER_TOKEN rejected" 64 "runtime.token_invalid_chars" 1000 \
    JUPYTER_TOKEN=$'0123456789abcdef\n0123456789abcdef' AUTO_TTL_SECONDS=60

# 3. TTL validation guards (including 64-bit integer overflow attempt)
run_case "AUTO_TTL_SECONDS=0 rejected" 64 "runtime.ttl_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=0
run_case "Leading zero AUTO_TTL_SECONDS=010 rejected" 64 "runtime.ttl_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=010
run_case "Negative AUTO_TTL_SECONDS rejected" 64 "runtime.ttl_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=-10
run_case "Non-numeric AUTO_TTL_SECONDS rejected" 64 "runtime.ttl_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=abc
run_case "AUTO_TTL_SECONDS=604801 rejected" 64 "runtime.ttl_out_of_range" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=604801
run_case "64-bit signed overflow AUTO_TTL_SECONDS rejected" 64 "runtime.ttl_out_of_range" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=9223372036854775808
run_case "Huge overflow AUTO_TTL_SECONDS rejected" 64 "runtime.ttl_out_of_range" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=999999999999999999999999

# 4. Port validation guards
run_case "Privileged JUPYTER_PORT=80 rejected" 64 "runtime.port_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=60 JUPYTER_PORT=80
run_case "Out-of-range JUPYTER_PORT=70000 rejected" 64 "runtime.port_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=60 JUPYTER_PORT=70000
run_case "Overflow JUPYTER_PORT rejected" 64 "runtime.port_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=60 JUPYTER_PORT=9223372036854775808
run_case "Non-numeric JUPYTER_PORT=abc rejected" 64 "runtime.port_invalid" 1000 \
    JUPYTER_TOKEN="${VALID_TOKEN}" AUTO_TTL_SECONDS=60 JUPYTER_PORT=abc

# 5. JSON escaping with special characters in SESSION_ID
make_mock_id 1000
set +e
special_out="$(env -i PATH="${MOCK_BIN}:/usr/bin:/bin" SESSION_ID='sess-"quote"\slash' bash "${ENTRYPOINT}" 2>&1)"
set -e
if python - "$special_out" <<'PY'
import json, sys
obj = json.loads(sys.argv[1].splitlines()[0])
assert obj["session_id"] == 'sess-"quote"\\slash', f"Bad session_id: {obj['session_id']!r}"
PY
then
    pass "JSON escaping preserves quotes/backslashes in SESSION_ID"
else
    fail "JSON escaping failed for SESSION_ID (out=${special_out})"
fi

echo "=== Summary: ${passed} passed, ${failed} failed ==="
[[ "${failed}" -eq 0 ]]
