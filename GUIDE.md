# GPUBuddy User Guide

This guide walks through sharing a session as a host and connecting to it from VS Code as a collaborator.

## How it works

There are two sides:

- **Host**: runs the isolated Docker container, a local `cloudflared` tunnel, and the `gpud` daemon (either through the built-in web UI or the CLI).
- **Collaborator**: installs the GPUBuddy VS Code extension, pastes a Join Code, and runs notebooks against the host's container.

The container binds only to `127.0.0.1` on the host. External access goes through a temporary `https://*.trycloudflare.com` tunnel protected by a random 256-bit token.

---

## For the host

### 1. Prerequisites

**Windows (WSL2)**
- Docker Desktop with the WSL2 backend enabled
- NVIDIA Windows driver with WSL2 CUDA support (only needed for GPU sharing)
- `cloudflared` on `PATH` (install with `winget install Cloudflare.cloudflared`)

**Linux**
- Docker Engine (`docker` usable without `sudo`, or run with appropriate permissions)
- NVIDIA drivers and the NVIDIA Container Toolkit (only needed for GPU sharing)
- `cloudflared` on `PATH`

### 2. Build the runtime image

Download the repository source from the [Releases page](https://github.com/jashndx/GPUBuddy/releases) (or clone it), then build the container image once:

```bash
# With an NVIDIA GPU (pulls PyTorch + CUDA runtime, ~3 to 4 GB)
docker build -t gpubuddy-runtime:dev runtime/

# For CPU-only testing (small image, ~150 MB)
docker build --build-arg BASE_IMAGE=python:3.11-slim -t gpubuddy-runtime:dev runtime/
```

### 3. Download `gpud`

Grab the matching binary from the latest release:
- Windows: `gpud-windows-amd64.exe`
- Linux: `gpud-linux-amd64` (run `chmod +x gpud-linux-amd64`)

### 4. Start a session

**Using the Host GUI (easiest)**
- On Windows, double-click `gpud-windows-amd64.exe` (or run `.\gpud-windows-amd64.exe ui`).
- On Linux, run `./gpud-linux-amd64 ui`.

Your browser will open a local dashboard on `127.0.0.1`. Check the four status pills at the top (`Docker`, `NVIDIA GPU`, `cloudflared`, `Runtime Img`), pick your TTL, memory, and `/dev/shm` size, and click **Start Sharing Session**.

Once the status turns green (`Live`), click **Copy** next to the Join Code and send it privately to your collaborator. Anyone with that code has full access to the sandboxed container until the TTL expires or you stop the session.

**Using the CLI**
```bash
# Share GPU 0 for 2 hours with 16 GB RAM and 2 GB /dev/shm
./gpud share --ttl 2h --gpu 0 --mem 16g --shm 2g

# Optional: limit CPU cores and delete the workspace folder on exit
./gpud share --ttl 1h --gpu 0 --mem 8g --shm 2g --cpus 4 --wipe

# Test without a GPU
./gpud share --no-gpu --ttl 30m --mem 2g --shm 512m
```

From a second terminal you can check or stop the session:
```bash
./gpud status
./gpud kill
```

### 5. Stopping and cleanup

Click **Stop Session & Release VRAM** in the UI, press `Ctrl+C`, run `gpud kill`, or let the TTL run out. GPUBuddy stops the `cloudflared` tunnel, force-removes the Docker container so VRAM is freed, and prints the host workspace folder path.

By default, the workspace folder is kept on disk so you do not lose notebooks or checkpoints. Turn on **Wipe workspace on exit** (or pass `--wipe`) if you want it deleted automatically.

---

## For the collaborator

### 1. Prerequisites

- VS Code 1.85 or newer
- The official Microsoft Jupyter extension (`ms-toolsai.jupyter`)
- `gpubuddy-vscode-0.5.0.vsix` from the [Releases page](https://github.com/jashndx/GPUBuddy/releases)

### 2. Install the extension

From a terminal:
```bash
code --install-extension gpubuddy-vscode-0.5.0.vsix
```

Or inside VS Code: open Extensions (`Ctrl+Shift+X`), click the `...` menu in the top-right corner, pick **Install from VSIX...**, and select the file.

### 3. Connect with a Join Code

1. Press `Ctrl+Shift+P` and run **`GPUBuddy: Connect with Code`**.
2. Paste the `GPUB-...` Join Code from your host.
3. Wait a second for the `/api/status` check to pass. You will see the remaining time in the bottom-left status bar (it turns amber when 5 minutes are left).
4. Open any `.ipynb` file, click the kernel picker in the top-right corner, choose **Select Another Kernel...**, then **Existing Jupyter Server...**.
5. Paste the URI that GPUBuddy copied to your clipboard. For remote HTTPS sessions it looks like `http://127.0.0.1:<port>/?token=...` because the extension runs a local TLS bridge on loopback to avoid proxy stalls in VS Code.
6. Select **`Python 3 (ipykernel)`** and run a cell.

If your clipboard gets overwritten, click the status bar item (or run **`GPUBuddy: Copy Server URI`**) to copy it again.

### 4. Installing packages in a notebook

You can install Python packages directly from a cell without restarting the kernel:
```python
!pip install numpy pandas
import numpy as np
print(np.__version__)
```

### 5. Disconnecting

Click the status bar item and select **Disconnect**, or run **`GPUBuddy: Disconnect`** from the Command Palette. This closes the local bridge and restores your previous Jupyter settings. If the host stops the session or the TTL runs out, the extension disconnects automatically within about 30 seconds.

---

## Common issues

**`getaddrinfo ENOTFOUND ...trycloudflare.com`**
Brand-new Cloudflare quick tunnel domains sometimes take 15 to 30 seconds to propagate through DNS. Wait a moment and try connecting again. On Windows, `ipconfig /flushdns` helps if the failed lookup was cached.

**`Response HTTP 530`**
Cloudflare cannot reach the host tunnel, usually because the host session stopped or `cloudflared` exited. Ask the host to check the Activity Log in the Host GUI and start a new session if needed.

**Old `http://127.0.0.1:18888/` errors in the Jupyter output panel**
Those come from a previously cached server entry in VS Code. In **Select a Jupyter Server**, click the trash icon next to old entries and paste the current URI from GPUBuddy.

**Testing logs inside VS Code**
Open the Output panel (`Ctrl+Shift+U`) and select **GPUBuddy** in the dropdown. Session tokens are always redacted in logs.
