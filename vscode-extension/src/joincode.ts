/**
 * Pure Join Code decode, validation, and countdown helpers (no vscode dependency)
 * so they can be unit-tested directly with Node's built-in test runner.
 */

export const JOIN_CODE_PREFIX = "GPUB-";
export const MIN_TOKEN_LENGTH = 32;

export interface JoinCodePayload {
  url: string;
  token: string;
  gpu: string;
  expiresAt: string;
}

export function decodeJoinCode(rawCode: string): JoinCodePayload {
  const trimmed = rawCode.trim();
  if (!trimmed.startsWith(JOIN_CODE_PREFIX)) {
    throw new Error(`Invalid Join Code: must start with "${JOIN_CODE_PREFIX}".`);
  }

  const encoded = trimmed.slice(JOIN_CODE_PREFIX.length);
  if (!encoded) {
    throw new Error("Invalid Join Code: payload is empty.");
  }

  let decodedJson: string;
  try {
    decodedJson = Buffer.from(encoded, "base64url").toString("utf8");
  } catch {
    throw new Error("Invalid Join Code: base64url decoding failed.");
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(decodedJson);
  } catch {
    throw new Error("Invalid Join Code: payload is not valid JSON.");
  }

  if (typeof parsed !== "object" || parsed === null) {
    throw new Error("Invalid Join Code: payload must be a JSON object.");
  }

  const obj = parsed as Record<string, unknown>;
  const urlStr = typeof obj.url === "string" ? obj.url.trim() : "";
  const token = typeof obj.token === "string" ? obj.token : "";
  const gpu = typeof obj.gpu === "string" ? obj.gpu.trim() : "";
  const expiresAt = typeof obj.expiresAt === "string" ? obj.expiresAt.trim() : "";

  if (!urlStr) {
    throw new Error("Invalid Join Code: missing 'url'.");
  }
  let parsedUrl: URL;
  try {
    parsedUrl = new URL(urlStr);
  } catch {
    throw new Error("Invalid Join Code: malformed 'url'.");
  }
  if (parsedUrl.protocol !== "https:") {
    const isLocalHttp =
      parsedUrl.protocol === "http:" &&
      (parsedUrl.hostname === "127.0.0.1" || parsedUrl.hostname === "localhost");
    if (!isLocalHttp) {
      throw new Error("Invalid Join Code: non-local server URL must use https://.");
    }
  }

  if (token.length < MIN_TOKEN_LENGTH || /[\s\x00-\x1f\x7f]/.test(token)) {
    throw new Error("Invalid Join Code: 'token' does not meet security policy.");
  }
  if (!gpu) {
    throw new Error("Invalid Join Code: missing 'gpu'.");
  }
  const expiresMs = Date.parse(expiresAt);
  if (Number.isNaN(expiresMs)) {
    throw new Error("Invalid Join Code: 'expiresAt' must be a valid ISO/RFC3339 timestamp.");
  }

  return {
    url: urlStr.replace(/\/+$/, ""),
    token,
    gpu,
    expiresAt,
  };
}

export function isExpired(expiresAt: string, nowMs: number = Date.now()): boolean {
  const expiresMs = Date.parse(expiresAt);
  if (Number.isNaN(expiresMs)) {
    return true;
  }
  return nowMs >= expiresMs;
}

export function formatRemaining(remainingMs: number): string {
  if (remainingMs <= 0) {
    return "00:00 left";
  }
  const totalSeconds = Math.floor(remainingMs / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (hours > 0) {
    return `${pad(hours)}:${pad(minutes)} left`;
  }
  return `${pad(minutes)}:${pad(seconds)} left`;
}

export function buildJupyterServerUri(payload: JoinCodePayload): string {
  const base = payload.url.includes("?") ? payload.url : `${payload.url}/`;
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}token=${encodeURIComponent(payload.token)}`;
}

/**
 * Computes server-minus-local clock offset (ms) from an HTTP Date header so
 * client countdowns and expiry checks stay accurate even under local clock skew.
 */
export function computeClockOffsetMs(
  serverDateHeader: string | undefined,
  localNowMs: number = Date.now()
): number {
  if (!serverDateHeader) {
    return 0;
  }
  const serverMs = Date.parse(serverDateHeader);
  if (Number.isNaN(serverMs)) {
    return 0;
  }
  return serverMs - localNowMs;
}

export function getAdjustedRemainingMs(
  expiresAt: string,
  clockOffsetMs: number,
  localNowMs: number = Date.now()
): number {
  const expiresMs = Date.parse(expiresAt);
  if (Number.isNaN(expiresMs)) {
    return 0;
  }
  return expiresMs - (localNowMs + clockOffsetMs);
}
