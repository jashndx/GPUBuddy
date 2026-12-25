import * as http from "node:http";
import * as https from "node:https";
import * as vscode from "vscode";
import {
  JoinCodePayload,
  buildJupyterServerUri,
  decodeJoinCode,
  formatRemaining,
  isExpired,
} from "./joincode";

interface ActiveSession {
  payload: JoinCodePayload;
  serverUri: string;
  timer: NodeJS.Timeout;
  warnedLowTtl: boolean;
}

const STATE_PREV_SERVER_TYPE = "gpubuddy.previousJupyterServerType";
const STATE_PREV_SERVER_URI = "gpubuddy.previousJupyterServerUri";

let statusBarItem: vscode.StatusBarItem | undefined;
let activeSession: ActiveSession | undefined;

function pingSession(
  payload: JoinCodePayload,
  token?: vscode.CancellationToken
): Promise<void> {
  const statusUrl = new URL(
    `${payload.url}/api/status?token=${encodeURIComponent(payload.token)}`
  );
  const client = statusUrl.protocol === "https:" ? https : http;

  return new Promise<void>((resolve, reject) => {
    let settled = false;
    const finish = (fn: () => void) => {
      if (!settled) {
        settled = true;
        clearTimeout(hardTimer);
        cancelDisp?.dispose();
        fn();
      }
    };

    const req = client.get(
      statusUrl,
      { headers: { Accept: "application/json", Connection: "close" } },
      (res) => {
        const status = res.statusCode ?? 0;
        res.resume(); // Always drain response so socket closes immediately.
        if (status === 401 || status === 403) {
          finish(() =>
            reject(
              new Error(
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
        finish(resolve);
      }
    );

    const hardTimer = setTimeout(() => {
      req.destroy();
      finish(() =>
        reject(new Error("Timed out reaching remote GPU server (/api/status)."))
      );
    }, 8000);

    const cancelDisp = token?.onCancellationRequested(() => {
      req.destroy();
      finish(() => reject(new Error("Connection check cancelled.")));
    });

    req.on("error", (err) => {
      finish(() => reject(err));
    });
  });
}

function getWarningThresholdMs(): number {
  const cfg = vscode.workspace.getConfiguration("gpubuddy");
  const mins = cfg.get<number>("warnBeforeExpiryMinutes", 5);
  return Math.max(1, mins) * 60 * 1000;
}

function updateStatusBar(): void {
  if (!statusBarItem || !activeSession) {
    return;
  }
  const expiresMs = Date.parse(activeSession.payload.expiresAt);
  const remainingMs = expiresMs - Date.now();

  if (remainingMs <= 0) {
    const gpu = activeSession.payload.gpu;
    void disconnect(false);
    void vscode.window.showWarningMessage(
      `GPUBuddy session on ${gpu} has expired and was disconnected.`
    );
    return;
  }

  const warnThresholdMs = getWarningThresholdMs();
  const label = `$(zap) ${activeSession.payload.gpu} • ${formatRemaining(remainingMs)}`;
  statusBarItem.text = label;
  statusBarItem.tooltip = `Connected to GPUBuddy (${activeSession.payload.url})\nExpires: ${new Date(expiresMs).toLocaleString()}\nClick to disconnect`;
  statusBarItem.command = "gpubuddy.disconnect";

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

let extensionContextRef: vscode.ExtensionContext | undefined;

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

  if (isExpired(payload.expiresAt)) {
    void vscode.window.showErrorMessage(
      `GPUBuddy: This Join Code expired at ${new Date(payload.expiresAt).toLocaleString()}. Ask the host for a new code.`
    );
    return;
  }

  try {
    await vscode.window.withProgress(
      {
        location: vscode.ProgressLocation.Notification,
        title: `GPUBuddy: Verifying remote GPU (${payload.gpu})...`,
        cancellable: true,
      },
      async (_progress, cancelToken) => {
        await pingSession(payload, cancelToken);
      }
    );
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    void vscode.window.showErrorMessage(`GPUBuddy connection failed: ${msg}`);
    return;
  }

  if (activeSession) {
    clearInterval(activeSession.timer);
  }

  const serverUri = buildJupyterServerUri(payload);
  const registered = await registerJupyterSettings(context, serverUri);
  await vscode.env.clipboard.writeText(serverUri);

  const timer = setInterval(updateStatusBar, 1000);
  activeSession = {
    payload,
    serverUri,
    timer,
    warnedLowTtl: false,
  };
  updateStatusBar();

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

async function disconnect(notify: boolean = true): Promise<void> {
  if (activeSession) {
    clearInterval(activeSession.timer);
    activeSession = undefined;
  }
  if (statusBarItem) {
    statusBarItem.backgroundColor = undefined;
    statusBarItem.hide();
  }
  if (extensionContextRef) {
    await restoreJupyterSettings(extensionContextRef);
  }
  if (notify) {
    void vscode.window.showInformationMessage(
      "GPUBuddy: Disconnected and restored Jupyter server settings."
    );
  }
}

export function activate(context: vscode.ExtensionContext): void {
  extensionContextRef = context;
  statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 100);
  context.subscriptions.push(statusBarItem);

  context.subscriptions.push(
    vscode.commands.registerCommand("gpubuddy.connectWithCode", () => connectWithCode(context)),
    vscode.commands.registerCommand("gpubuddy.disconnect", () => disconnect(true))
  );
}

export function deactivate(): void {
  if (activeSession) {
    clearInterval(activeSession.timer);
    activeSession = undefined;
  }
}
