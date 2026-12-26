# GPUBuddy for VS Code

Connect straight from VS Code to an isolated, TTL-bounded remote GPU session using a single `GPUB-...` Join Code — like a private Colab/Kaggle kernel backed by a host's Docker + NVIDIA GPU.

## Features
- **`GPUBuddy: Connect with Code`** — Masked Join Code prompt (`GPUB-<base64url>`), live `/api/status` verification, and HTTP `Date` clock-skew compensation.
- **Built-in Loopback TLS Bridge** — Automatically proxies remote `https://*.trycloudflare.com` sessions over a strict-TLS loopback bridge (`127.0.0.1:0`) so `ms-toolsai.jupyter` stays immune to Electron proxy/fetch stalls.
- **Live Status Bar Countdown** — Updates every second (`⚡ RTX 4060 • 01:58 left`) with a configurable 5-minute low-TTL warning and QuickPick menu (**Copy Server URI** / **Select Jupyter Kernel** / **Disconnect**).
- **Encrypted Persistence** — Stores session tokens in VS Code `SecretStorage` so your countdown survives opening folders and reloading windows.
- **Auto-Disconnect on Teardown** — 30s live heartbeat cleans up settings automatically if the host ends the session or the TTL expires.

## Usage
1. Install the [Microsoft Jupyter extension](https://marketplace.visualstudio.com/items?itemName=ms-toolsai.jupyter) (`ms-toolsai.jupyter`).
2. Get a `GPUB-...` Join Code from a host running `gpud share` (see [GPUBuddy on GitHub](https://github.com/jashndx/GPUBuddy)).
3. Press `Ctrl+Shift+P` → **`GPUBuddy: Connect with Code`** → paste the Join Code.
4. Select **`Existing Jupyter Server...`** in your `.ipynb` notebook and paste the copied `http://127.0.0.1:<port>/?token=...` URI.
5. Run **`GPUBuddy: Disconnect`** (or click the status bar item) when done.

## Configuration
- `gpubuddy.warnBeforeExpiryMinutes` (default `5`) — Minutes remaining before highlighting the status bar in warning amber.

## License
MIT — https://github.com/jashndx/GPUBuddy/blob/main/LICENSE
