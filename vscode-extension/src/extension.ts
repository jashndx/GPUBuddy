import * as net from "node:net";
import * as tls from "node:tls";
import * as vscode from "vscode";
import { LocalTlsBridge, startLocalBridge } from "./bridge";
import {
  JoinCodePayload,
  buildJupyterServerUri,
  computeClockOffsetMs,
  decodeJoinCode,
  formatRemaining,
  getAdjustedRemainingMs,
} from "./joincode";

interface StoredSessionMeta {
  url: string;
  gpu: string;
  expiresAt: string;
  clockOffsetMs: number;
}

interface ActiveSession {
  payload: JoinCodePayload;
  serverUri: string;
  bridge?: LocalTlsBridge;
  clockOffsetMs: number;
  timer: NodeJS.Timeout;
  heartbeatTimer: NodeJS.Timeout;
  heartbeatFailures: number;
  warnedLowTtl: boolean;
}

class AuthError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "AuthError";
  }
}

const STATE_PREV_SERVER_TYPE = "gpubuddy.previousJupyterServerType";
const STATE_PREV_SERVER_URI = "gpubuddy.previousJupyterServerUri";
const STATE_SESSION_META = "gpubuddy.activeSessionMeta";
const SECRET_SESSION_TOKEN = "gpubuddy.activeSessionToken";
const HEARTBEAT_INTERVAL_MS = 30_000;
const MAX_TRANSIENT_HEARTBEAT_FAILURES = 3;

let statusBarItem: vscode.StatusBarItem | undefined;
let activeSession: ActiveSession | undefined;
let extensionContextRef: vscode.ExtensionContext | undefined;
let outputChannel: vscode.OutputChannel | undefined;

function log(msg: string): void {
  outputChannel?.appendLine(`[${new Date().toISOString()}] ${msg}`);
}

/**
 * Performs a minimal HTTP/1.1 GET directly over node:tls / node:net so it is
 * immune to VS Code Electron's monkey-patched fetch() and @vscode/proxy-agent stalls.
 */
function pingSession(
  payload: JoinCodePayload,
  token?: vscode.CancellationToken
): Promise<{ clockOffsetMs: number }> {
  const statusUrl = new URL(
    `${payload.url}/api/status?token=${encodeURIComponent(payload.token)}`
  );
  const isHttps = statusUrl.protocol === "https:";
  const port = Number(statusUrl.port) || (isHttps ? 443 : 80);
  const t0 = Date.now();
  log(`Pinging ${statusUrl.origin}/api/status via direct ${isHttps ? "TLS" : "TCP"} (token redacted)`);

  return new Promise<{ clockOffsetMs: number }>((resolve, reject) => {
    let settled = false;
    let rawHeaders = "";
    let socket: net.Socket | tls.TLSSocket | undefined;

    const finish = (fn: () => void) => {
      if (!settled) {
        settled = true;
        clearTimeout(hardTimer);
        cancelDisp?.dispose();
        socket?.destroy();
        fn();
      }
    };

    const sendRequest = () => {
      const hostHeader =
        statusUrl.port && statusUrl.port !== (isHttps ? "443" : "80")
          ? `${statusUrl.hostname}:${statusUrl.port}`
          : statusUrl.hostname;
      const reqText =
        `GET ${statusUrl.pathname}${statusUrl.search} HTTP/1.1\r\n` +
        `Host: ${hostHeader}\r\n` +
        `Accept: application/json\r\n` +
        `Connection: close\r\n\r\n`;
      socket?.write(reqText);
    };

    const onConnected = () => {
      log(`${isHttps ? "TLS handshake" : "TCP connect"} done (+${Date.now() - t0}ms)`);
      sendRequest();
    };

    socket = isHttps
      ? tls.connect(
          {
            host: statusUrl.hostname,
            port,
            servername: statusUrl.hostname,
            rejectUnauthorized: true,
          },
          onConnected
        )
      : net.connect(
          {
            host: statusUrl.hostname,
            port,
            family: 4,
          },
          onConnected
        );

    socket.on("data", (chunk: Buffer) => {
      rawHeaders += chunk.toString("latin1");
      const headerEnd = rawHeaders.indexOf("\r\n\r\n");
      if (headerEnd === -1) {
        return;
      }
      const head = rawHeaders.slice(0, headerEnd);
      const lines = head.split("\r\n");
      const statusMatch = /^HTTP\/1\.[01]\s+(\d{3})/.exec(lines[0] ?? "");
      const status = statusMatch ? Number(statusMatch[1]) : 0;

      let dateHeader: string | undefined;
      for (const line of lines.slice(1)) {
        const idx = line.indexOf(":");
        if (idx > 0 && line.slice(0, idx).trim().toLowerCase() === "date") {
          dateHeader = line.slice(idx + 1).trim();
          break;
        }
      }

      log(`Response HTTP ${status} in ${Date.now() - t0}ms`);
      if (status === 401 || status === 403) {
        finish(() =>
          reject(
            new AuthError(
              "Authentication rejected by remote GPU server (invalid or revoked token)."
            )
          )
        );
        return;
      }
      if (status < 200 || status >= 300) {
        finish(() =>
          reject(new Error(`Remote GPU server returned HTTP ${status}.`))
        );
        return;
      }
      finish(() => resolve({ clockOffsetMs: computeClockOffsetMs(dateHeader) }));
    });

    socket.on("error", (err) => {
      log(`Socket error after ${Date.now() - t0}ms: ${err.message}`);
      finish(() => reject(err));
    });

    socket.on("close", () => {
      if (!settled) {
        log(`Socket closed before HTTP headers (+${Date.now() - t0}ms)`);
        finish(() =>
          reject(new Error("Connection closed before receiving HTTP response."))
        );
      }
    });

    const hardTimer = setTimeout(() => {
      log(`Timed out after ${Date.now() - t0}ms waiting for ${statusUrl.origin}/api/status`);
      finish(() =>
        reject(new Error("Timed out reaching remote GPU server (/api/status)."))
      );
    }, 20000);

    const cancelDisp = token?.onCancellationRequested(() => {
      log("Connection check cancelled by user");
      finish(() => reject(new Error("Connection check cancelled.")));
    });
  });
}

function getWarningThresholdMs(): number {
  const cfg = vscode.workspace.getConfiguration("gpubuddy");
  const mins = cfg.get<number>("warnBeforeExpiryMinutes", 5);
  return Math.max(1, mins) * 60 * 1000;
}

async function persistSession(
  context: vscode.ExtensionContext,
  payload: JoinCodePayload,
  clockOffsetMs: number
): Promise<void> {
  const meta: StoredSessionMeta = {
    url: payload.url,
    gpu: payload.gpu,
    expiresAt: payload.expiresAt,
    clockOffsetMs,
  };
  await context.globalState.update(STATE_SESSION_META, meta);
  await context.secrets.store(SECRET_SESSION_TOKEN, payload.token);
}

async function clearPersistedSession(context: vscode.ExtensionContext): Promise<void> {
  await context.globalState.update(STATE_SESSION_META, undefined);
  await context.secrets.delete(SECRET_SESSION_TOKEN);
}

function updateStatusBar(): void {
  if (!statusBarItem || !activeSession) {
    return;
  }
  const expiresMs = Date.parse(activeSession.payload.expiresAt);
  const remainingMs = getAdjustedRemainingMs(
    activeSession.payload.expiresAt,
    activeSession.clockOffsetMs
  );

  if (remainingMs <= 0) {
    const gpu = activeSession.payload.gpu;
    void disconnect(false);
    void vscode.window.showWarningMessage(
      `GPUBuddy session on ${gpu} has expired and was disconnected.`
    );
    return;
  }

  const warnThresholdMs = getWarningThresholdMs();
  statusBarItem.text = `$(zap) ${activeSession.payload.gpu} • ${formatRemaining(remainingMs)}`;
  statusBarItem.tooltip = `Connected to GPUBuddy (${activeSession.payload.url})\nExpires: ${new Date(expiresMs).toLocaleString()}\nClick for options (Copy URI, Select Kernel, Disconnect)`;
  statusBarItem.command = "gpubuddy.statusMenu";

  if (remainingMs <= warnThresholdMs) {
    statusBarItem.backgroundColor = new vscode.ThemeColor("statusBarItem.warningBackground");
    if (!activeSession.warnedLowTtl) {
      activeSession.warnedLowTtl = true;
      const minsLeft = Math.max(1, Math.ceil(remainingMs / 60000));
      void vscode.window.showWarningMessage(
        `GPUBuddy session on ${activeSession.payload.gpu} expires in ~${minsLeft} minute(s). Save your notebook!`
      );
    }
  } else {
    statusBarItem.backgroundColor = undefined;
  }

  statusBarItem.show();
}

async function runHeartbeat(): Promise<void> {
  if (!activeSession) {
    return;
  }
  const current = activeSession;
  try {
    const { clockOffsetMs } = await pingSession(current.payload);
    if (activeSession !== current) {
      return;
    }
    current.clockOffsetMs = clockOffsetMs;
    current.heartbeatFailures = 0;
  } catch (err) {
    if (activeSession !== current) {
      return;
    }
    if (err instanceof AuthError) {
      const gpu = current.payload.gpu;
      await disconnect(false);
      void vscode.window.showWarningMessage(
        `GPUBuddy session on ${gpu} was revoked or ended by the host.`
      );
      return;
    }
    current.heartbeatFailures += 1;
    if (current.heartbeatFailures >= MAX_TRANSIENT_HEARTBEAT_FAILURES) {
      const gpu = current.payload.gpu;
      await disconnect(false);
      void vscode.window.showWarningMessage(
        `Lost connection to GPUBuddy host (${gpu}) after ${MAX_TRANSIENT_HEARTBEAT_FAILURES} failed checks. Session disconnected.`
      );
    }
  }
}

async function registerJupyterSettings(
  context: vscode.ExtensionContext,
  serverUri: string
): Promise<boolean> {
  try {
    const jupyterCfg = vscode.workspace.getConfiguration("jupyter");
    const prevType = jupyterCfg.get<string>("jupyterServerType");
    const prevUri = jupyterCfg.get<string>("jupyterServerURI");

    if (context.workspaceState.get(STATE_PREV_SERVER_TYPE) === undefined) {
      await context.workspaceState.update(STATE_PREV_SERVER_TYPE, prevType ?? null);
    }
    if (context.workspaceState.get(STATE_PREV_SERVER_URI) === undefined) {
      await context.workspaceState.update(STATE_PREV_SERVER_URI, prevUri ?? null);
    }

    const target =
      vscode.workspace.workspaceFolders && vscode.workspace.workspaceFolders.length > 0
        ? vscode.ConfigurationTarget.Workspace
        : vscode.ConfigurationTarget.Global;

    await jupyterCfg.update("jupyterServerType", "remote", target);
    await jupyterCfg.update("jupyterServerURI", serverUri, target);
    return true;
  } catch {
    // Newer VS Code Jupyter extension versions or hosts without ms-toolsai.jupyter
    // do not register jupyter.jupyterServerType / jupyter.jupyterServerURI.
    return false;
  }
}

async function restoreJupyterSettings(context: vscode.ExtensionContext): Promise<void> {
  try {
    const jupyterCfg = vscode.workspace.getConfiguration("jupyter");
    const prevType = context.workspaceState.get<string | null>(STATE_PREV_SERVER_TYPE);
    const prevUri = context.workspaceState.get<string | null>(STATE_PREV_SERVER_URI);

    const target =
      vscode.workspace.workspaceFolders && vscode.workspace.workspaceFolders.length > 0
        ? vscode.ConfigurationTarget.Workspace
        : vscode.ConfigurationTarget.Global;

    if (prevType !== undefined) {
      await jupyterCfg.update("jupyterServerType", prevType ?? undefined, target);
    }
    if (prevUri !== undefined) {
      await jupyterCfg.update("jupyterServerURI", prevUri ?? undefined, target);
    }
  } catch {
    // Ignore when Jupyter legacy settings are not registered.
  } finally {
    await context.workspaceState.update(STATE_PREV_SERVER_TYPE, undefined);
    await context.workspaceState.update(STATE_PREV_SERVER_URI, undefined);
  }
}

async function startActiveSession(
  context: vscode.ExtensionContext,
  payload: JoinCodePayload,
  clockOffsetMs: number
): Promise<string> {
  if (activeSession) {
    clearInterval(activeSession.timer);
    clearInterval(activeSession.heartbeatTimer);
    await activeSession.bridge?.close();
  }

  let bridge: LocalTlsBridge | undefined;
  let effectiveUri = buildJupyterServerUri(payload);
  // For remote HTTPS tunnels, start a loopback TCP->TLS bridge so ms-toolsai.jupyter
  // connects via 127.0.0.1 (immune to VS Code @vscode/proxy-agent / node-fetch stalls).
  if (payload.url.startsWith("https://")) {
    try {
      bridge = await startLocalBridge(payload.url, log);
      effectiveUri = buildJupyterServerUri({
        ...payload,
        url: bridge.url,
      });
    } catch (err) {
      log(`Failed to start local TLS bridge (falling back to direct URL): ${err instanceof Error ? err.message : String(err)}`);
    }
  }

  const timer = setInterval(updateStatusBar, 1000);
  const heartbeatTimer = setInterval(() => {
    void runHeartbeat();
  }, HEARTBEAT_INTERVAL_MS);

  activeSession = {
    payload,
    serverUri: effectiveUri,
    bridge,
    clockOffsetMs,
    timer,
    heartbeatTimer,
    heartbeatFailures: 0,
    warnedLowTtl: false,
  };
  void persistSession(context, payload, clockOffsetMs);
  updateStatusBar();
  return effectiveUri;
}

async function connectWithCode(context: vscode.ExtensionContext): Promise<void> {
  const rawCode = await vscode.window.showInputBox({
    title: "GPUBuddy: Connect with Code",
    prompt: "Paste the GPUB-... Join Code shared by your host",
    placeHolder: "GPUB-...",
    ignoreFocusOut: true,
    password: true,
    validateInput: (value) => {
      if (!value.trim()) {
        return "Join Code is required.";
      }
      if (!value.trim().startsWith("GPUB-")) {
        return "Join Code must start with GPUB-.";
      }
      return undefined;
    },
  });

  if (!rawCode) {
    return;
  }

  let payload: JoinCodePayload;
  try {
    payload = decodeJoinCode(rawCode);
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    void vscode.window.showErrorMessage(`GPUBuddy: ${msg}`);
    return;
  }

  // Ping server first so we can adjust for local/host clock skew using the HTTP Date header.
  let clockOffsetMs = 0;
  try {
    await vscode.window.withProgress(
      {
        location: vscode.ProgressLocation.Notification,
        title: `GPUBuddy: Verifying remote GPU (${payload.gpu})...`,
        cancellable: true,
      },
      async (_progress, cancelToken) => {
        const res = await pingSession(payload, cancelToken);
        clockOffsetMs = res.clockOffsetMs;
      }
    );
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    void vscode.window.showErrorMessage(`GPUBuddy connection failed: ${msg}`);
    return;
  }

  if (getAdjustedRemainingMs(payload.expiresAt, clockOffsetMs) <= 0) {
    void vscode.window.showErrorMessage(
      `GPUBuddy: This Join Code expired at ${new Date(payload.expiresAt).toLocaleString()}. Ask the host for a new code.`
    );
    return;
  }

  const serverUri = await startActiveSession(context, payload, clockOffsetMs);
  const registered = await registerJupyterSettings(context, serverUri);
  await vscode.env.clipboard.writeText(serverUri);

  const detail = registered
    ? "Server URI configured and copied to clipboard for the Jupyter kernel picker."
    : "Server URI copied to clipboard (install ms-toolsai.jupyter and paste into Existing Jupyter Server).";

  const choice = await vscode.window.showInformationMessage(
    `Connected to GPUBuddy GPU: ${payload.gpu}. ${detail}`,
    "Select Kernel"
  );
  if (choice === "Select Kernel") {
    try {
      await vscode.commands.executeCommand("jupyter.selectjupyteruri");
    } catch {
      // Jupyter extension may not be installed yet; ignore cleanly.
    }
  }
}

async function copyServerUri(): Promise<void> {
  if (!activeSession) {
    void vscode.window.showInformationMessage("GPUBuddy: No active session to copy.");
    return;
  }
  await vscode.env.clipboard.writeText(activeSession.serverUri);
  void vscode.window.showInformationMessage(
    `GPUBuddy: Server URI for ${activeSession.payload.gpu} copied to clipboard.`
  );
}

async function showStatusMenu(): Promise<void> {
  if (!activeSession) {
    return;
  }
  const remaining = formatRemaining(
    getAdjustedRemainingMs(activeSession.payload.expiresAt, activeSession.clockOffsetMs)
  );
  const pick = await vscode.window.showQuickPick(
    [
      { label: "$(clippy) Copy Server URI", action: "copy" },
      { label: "$(server) Select Jupyter Kernel", action: "kernel" },
      { label: "$(debug-disconnect) Disconnect", action: "disconnect" },
    ],
    {
      title: `GPUBuddy: ${activeSession.payload.gpu} (${remaining})`,
      placeHolder: "Choose an action",
    }
  );
  if (!pick) {
    return;
  }
  if (pick.action === "copy") {
    await copyServerUri();
  } else if (pick.action === "kernel") {
    try {
      await vscode.commands.executeCommand("jupyter.selectjupyteruri");
    } catch {
      void vscode.window.showWarningMessage(
        "Install the Microsoft Jupyter extension (ms-toolsai.jupyter) to pick a kernel."
      );
    }
  } else if (pick.action === "disconnect") {
    await disconnect(true);
  }
}

async function disconnect(notify: boolean = true): Promise<void> {
  if (activeSession) {
    clearInterval(activeSession.timer);
    clearInterval(activeSession.heartbeatTimer);
    await activeSession.bridge?.close();
    activeSession = undefined;
  }
  if (statusBarItem) {
    statusBarItem.backgroundColor = undefined;
    statusBarItem.hide();
  }
  if (extensionContextRef) {
    await clearPersistedSession(extensionContextRef);
    await restoreJupyterSettings(extensionContextRef);
  }
  if (notify) {
    void vscode.window.showInformationMessage(
      "GPUBuddy: Disconnected and restored Jupyter server settings."
    );
  }
}

async function rehydrateSession(context: vscode.ExtensionContext): Promise<void> {
  const meta = context.globalState.get<StoredSessionMeta>(STATE_SESSION_META);
  if (!meta) {
    return;
  }
  const token = await context.secrets.get(SECRET_SESSION_TOKEN);
  if (!token) {
    await clearPersistedSession(context);
    await restoreJupyterSettings(context);
    return;
  }

  const payload: JoinCodePayload = {
    url: meta.url,
    token,
    gpu: meta.gpu,
    expiresAt: meta.expiresAt,
  };

  if (getAdjustedRemainingMs(payload.expiresAt, meta.clockOffsetMs) <= 0) {
    await disconnect(false);
    return;
  }

  try {
    const { clockOffsetMs } = await pingSession(payload);
    if (getAdjustedRemainingMs(payload.expiresAt, clockOffsetMs) <= 0) {
      await disconnect(false);
      return;
    }
    await startActiveSession(context, payload, clockOffsetMs);
  } catch {
    // Session ended or unreachable while VS Code was reloaded/closed; clean up stale state.
    await disconnect(false);
  }
}

export function activate(context: vscode.ExtensionContext): void {
  extensionContextRef = context;
  outputChannel = vscode.window.createOutputChannel("GPUBuddy");
  statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 100);
  context.subscriptions.push(outputChannel, statusBarItem);
  log("GPUBuddy extension activated.");

  context.subscriptions.push(
    vscode.commands.registerCommand("gpubuddy.connectWithCode", () => connectWithCode(context)),
    vscode.commands.registerCommand("gpubuddy.copyServerUri", () => copyServerUri()),
    vscode.commands.registerCommand("gpubuddy.statusMenu", () => showStatusMenu()),
    vscode.commands.registerCommand("gpubuddy.disconnect", () => disconnect(true))
  );

  // Restore active countdown automatically after opening a folder or reloading VS Code.
  void rehydrateSession(context);
}

export function deactivate(): void {
  if (activeSession) {
    clearInterval(activeSession.timer);
    clearInterval(activeSession.heartbeatTimer);
    void activeSession.bridge?.close();
    activeSession = undefined;
  }
}
