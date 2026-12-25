import * as net from "node:net";
import * as tls from "node:tls";

/**
 * Rewrites Host (and Origin if present) in an HTTP/1.x request header block so
 * Cloudflare Quick Tunnels route requests forwarded from 127.0.0.1:<bridgePort>
 * cleanly without triggering Origin/Host rejections.
 */
export function rewriteRequestHead(head: string, targetHostHeader: string, targetOrigin: string): string {
  const lines = head.split("\r\n");
  const isUpgrade = lines.some((l) => /^upgrade\s*:/i.test(l));
  let sawConnection = false;

  const out = lines.map((line, i) => {
    if (i === 0) {
      return line;
    }
    const colon = line.indexOf(":");
    if (colon <= 0) {
      return line;
    }
    const name = line.slice(0, colon).trim().toLowerCase();
    if (name === "host") {
      return `Host: ${targetHostHeader}`;
    }
    if (name === "origin") {
      return `Origin: ${targetOrigin}`;
    }
    if (name === "connection" && !isUpgrade) {
      sawConnection = true;
      return "Connection: close";
    }
    return line;
  });

  if (!isUpgrade && !sawConnection) {
    out.push("Connection: close");
  }
  return out.join("\r\n");
}

export interface LocalTlsBridge {
  port: number;
  url: string;
  close: () => Promise<void>;
}

/**
 * Starts a loopback-only (127.0.0.1:0) TCP -> TLS/TCP bridge to the remote
 * Jupyter endpoint. Lets VS Code's ms-toolsai.jupyter extension talk to
 * localhost (immune to @vscode/proxy-agent / node-fetch stalls on Windows)
 * while keeping full strict TLS encryption over the wire to Cloudflare.
 */
export function startLocalBridge(
  remoteBaseUrl: string,
  log?: (msg: string) => void
): Promise<LocalTlsBridge> {
  const remote = new URL(remoteBaseUrl);
  const isHttps = remote.protocol === "https:";
  const remotePort = Number(remote.port) || (isHttps ? 443 : 80);
  const defaultPort = isHttps ? "443" : "80";
  const targetHostHeader =
    remote.port && remote.port !== defaultPort
      ? `${remote.hostname}:${remote.port}`
      : remote.hostname;
  const targetOrigin = `${remote.protocol}//${targetHostHeader}`;

  const activeSockets = new Set<net.Socket>();

  const server = net.createServer((client) => {
    activeSockets.add(client);

    const upstream: net.Socket = isHttps
      ? tls.connect({
          host: remote.hostname,
          port: remotePort,
          servername: remote.hostname,
          rejectUnauthorized: true,
        })
      : net.connect({
          host: remote.hostname,
          port: remotePort,
        });
    activeSockets.add(upstream);

    let headRewritten = false;
    let buf = Buffer.alloc(0);

    const destroyBoth = () => {
      activeSockets.delete(client);
      activeSockets.delete(upstream);
      client.destroy();
      upstream.destroy();
    };

    client.on("data", (chunk: Buffer) => {
      if (headRewritten) {
        upstream.write(chunk);
        return;
      }
      buf = Buffer.concat([buf, chunk]);
      const sepIdx = buf.indexOf("\r\n\r\n");
      if (sepIdx === -1) {
        if (buf.length > 64 * 1024) {
          log?.("Bridge: oversized HTTP request headers; closing socket");
          destroyBoth();
        }
        return;
      }
      headRewritten = true;
      const rawHead = buf.subarray(0, sepIdx).toString("latin1");
      const remainder = buf.subarray(sepIdx + 4);
      const rewritten = rewriteRequestHead(rawHead, targetHostHeader, targetOrigin);
      upstream.write(rewritten + "\r\n\r\n");
      if (remainder.length > 0) {
        upstream.write(remainder);
      }
      // After the initial request headers are rewritten, transparently pipe
      // everything else (including full-duplex Jupyter WebSocket frames!).
      client.pipe(upstream);
    });

    upstream.pipe(client);
    client.on("error", destroyBoth);
    upstream.on("error", (err) => {
      log?.(`Bridge upstream error: ${err.message}`);
      destroyBoth();
    });
    client.on("close", destroyBoth);
    upstream.on("close", destroyBoth);
  });

  return new Promise<LocalTlsBridge>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      if (!addr || typeof addr === "string") {
        server.close();
        reject(new Error("Failed to bind local loopback bridge."));
        return;
      }
      const url = `http://127.0.0.1:${addr.port}`;
      log?.(`Local TLS bridge listening on ${url} -> ${targetOrigin}`);
      resolve({
        port: addr.port,
        url,
        close: () =>
          new Promise<void>((res) => {
            for (const s of activeSockets) {
              s.destroy();
            }
            activeSockets.clear();
            server.close(() => res());
          }),
      });
    });
  });
}
