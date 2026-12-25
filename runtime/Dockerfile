# syntax=docker/dockerfile:1.7

# Configurable lightweight PyTorch + CUDA runtime base image (Q1: Option A)
ARG BASE_IMAGE=pytorch/pytorch:2.4.1-cuda12.1-cudnn9-runtime
FROM ${BASE_IMAGE}

# Non-root user identity parameterized for host bind-mount UID/GID parity (Q2: Option A)
ARG USER_NAME=gpubuddy
ARG USER_UID=1000
ARG USER_GID=1000

# Pinned minimal Jupyter runtime packages (Q5: Option A)
ARG JUPYTER_SERVER_VERSION=2.14.2
ARG IPYKERNEL_VERSION=6.29.5
ARG IPYWIDGETS_VERSION=8.1.5
ARG JUPYTERLAB_WIDGETS_VERSION=3.0.13

LABEL org.opencontainers.image.title="GPUBuddy Runtime" \
      org.opencontainers.image.description="Isolated non-root CUDA + Jupyter Server runtime with crash-safe TTL" \
      org.opencontainers.image.source="https://github.com/jashndx/GPUBuddy" \
      org.opencontainers.image.licenses="MIT"

ENV DEBIAN_FRONTEND=noninteractive \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    JUPYTER_PORT=8888 \
    AUTO_TTL_SECONDS=7200

# Install only minimal runtime utilities:
# - tini: PID 1 reaper and signal forwarder for Python/CUDA kernels
# - coreutils: guarantees GNU `timeout --signal=TERM --kill-after=15`
# - ca-certificates: TLS trust store
RUN apt-get update && apt-get install --no-install-recommends -y \
        tini \
        coreutils \
        ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# Create dedicated non-root user and group with predictable UID/GID.
# Pre-create user site-packages and ~/.local/bin so Python adds USER_SITE to sys.path
# on kernel startup — making `!pip install <pkg>` immediately importable without a restart.
RUN groupadd --gid "${USER_GID}" "${USER_NAME}" \
    && useradd --uid "${USER_UID}" --gid "${USER_GID}" \
               --create-home --home-dir "/home/${USER_NAME}" \
               --shell /bin/bash "${USER_NAME}" \
    && mkdir -p \
        /workspace \
        /etc/gpubuddy \
        "/home/${USER_NAME}/.local/bin" \
        "/home/${USER_NAME}/.local/share/jupyter/runtime" \
        "/home/${USER_NAME}/.jupyter" \
        "/home/${USER_NAME}/.ipython" \
    && chown -R "${USER_UID}:${USER_GID}" \
        /workspace \
        "/home/${USER_NAME}"

# Install minimal pinned Jupyter runtime dependencies (no JupyterLab UI bloat)
RUN pip install --no-cache-dir \
        "jupyter-server==${JUPYTER_SERVER_VERSION}" \
        "ipykernel==${IPYKERNEL_VERSION}" \
        "ipywidgets==${IPYWIDGETS_VERSION}" \
        "jupyterlab-widgets==${JUPYTERLAB_WIDGETS_VERSION}"

# Copy hardened server config and entrypoint with least-privilege permissions
# NOTE: JUPYTER_TOKEN is intentionally NOT baked into ENV; it must be injected at runtime.
COPY --chmod=0444 jupyter_server_config.py /etc/gpubuddy/jupyter_server_config.py
COPY --chmod=0755 entrypoint.sh /usr/local/bin/entrypoint.sh

# Drop root privileges permanently
USER ${USER_UID}:${USER_GID}
ENV HOME=/home/${USER_NAME} \
    PATH="/home/${USER_NAME}/.local/bin:${PATH}" \
    XDG_DATA_HOME=/home/${USER_NAME}/.local/share \
    XDG_CONFIG_HOME=/home/${USER_NAME}/.config \
    JUPYTER_CONFIG_DIR=/home/${USER_NAME}/.jupyter \
    JUPYTER_DATA_DIR=/home/${USER_NAME}/.local/share/jupyter \
    JUPYTER_RUNTIME_DIR=/home/${USER_NAME}/.local/share/jupyter/runtime

# Ensure Python's version-specific USER_SITE directory exists for the non-root user
# (works across any BASE_IMAGE Python version, e.g. 3.10, 3.11, 3.12).
RUN python -c "import os, site; os.makedirs(site.getusersitepackages(), exist_ok=True)"

WORKDIR /workspace
VOLUME ["/workspace"]
EXPOSE 8888

# Token-free readiness probe using Python stdlib TCP check (never exposes JUPYTER_TOKEN)
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD python -c "import os, socket; s = socket.create_connection(('127.0.0.1', int(os.environ.get('JUPYTER_PORT', '8888'))), 2); s.close()" || exit 1

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/entrypoint.sh"]
