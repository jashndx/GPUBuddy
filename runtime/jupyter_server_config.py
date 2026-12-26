"""Hardened Jupyter Server configuration for GPUBuddy runtime containers.

Defense-in-depth: even if the container entrypoint is overridden, this config
refuses to start without a valid JUPYTER_TOKEN and never allows root execution.
"""

import os
import re

c = get_config()  # noqa: F821  (injected by jupyter-server config loader)

MIN_TOKEN_LENGTH = 32
_INVALID_TOKEN_RE = re.compile(r"[\s\x00-\x1f\x7f]")


def _require_token() -> str:
    token = os.environ.get("JUPYTER_TOKEN", "")
    if not token:
        raise RuntimeError(
            "GPUBuddy security policy: JUPYTER_TOKEN must be set and non-empty."
        )
    if len(token) < MIN_TOKEN_LENGTH:
        raise RuntimeError(
            f"GPUBuddy security policy: JUPYTER_TOKEN must be at least {MIN_TOKEN_LENGTH} characters."
        )
    if _INVALID_TOKEN_RE.search(token):
        raise RuntimeError(
            "GPUBuddy security policy: JUPYTER_TOKEN must not contain whitespace or control characters."
        )
    return token


def _require_port() -> int:
    raw = os.environ.get("JUPYTER_PORT", "8888")
    try:
        port = int(raw)
    except ValueError as exc:
        raise RuntimeError("GPUBuddy config error: JUPYTER_PORT must be an integer.") from exc
    if not (1024 <= port <= 65535):
        raise RuntimeError(
            "GPUBuddy config error: JUPYTER_PORT must be between 1024 and 65535."
        )
    return port


# --- Network & Binding ---
# Container binds to 0.0.0.0:8888 internally; host daemon publishes ONLY to 127.0.0.1:<random-port>.
c.ServerApp.ip = "0.0.0.0"
c.ServerApp.port = _require_port()
c.ServerApp.port_retries = 0
c.ServerApp.open_browser = False

# Required when traffic is forwarded through cloudflared quick tunnels.
c.ServerApp.allow_remote_access = True
c.ServerApp.trust_xheaders = True

# --- Workspace & Privilege Boundaries ---
c.ServerApp.root_dir = "/workspace"
c.ServerApp.preferred_dir = "/workspace"
c.ServerApp.allow_root = False

# --- Authentication (Token-only, never disabled) ---
c.IdentityProvider.token = _require_token()
c.ServerApp.allow_unauthenticated_access = False
c.PasswordIdentityProvider.hashed_password = ""
c.ServerApp.disable_check_xsrf = False

# --- Hygiene, Hardening & Logging ---
c.FileContentsManager.delete_to_trash = False
# Disable unused browser terminal endpoint by default (eliminates TermSocket surface).
# Opt back in explicitly with GPUBUDDY_ENABLE_TERMINALS=1 if needed.
c.ServerApp.terminals_enabled = os.environ.get("GPUBUDDY_ENABLE_TERMINALS", "0") == "1"
c.ServerApp.terminado_settings = {"shell_command": ["/bin/bash"]}
c.ServerApp.log_level = os.environ.get("JUPYTER_LOG_LEVEL", "INFO")
