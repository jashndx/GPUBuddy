import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { rewriteRequestHead } from "../bridge";

describe("rewriteRequestHead", () => {
  it("rewrites Host and Origin headers to match the remote tunnel", () => {
    const raw = [
      "GET /api/kernelspecs?token=abc HTTP/1.1",
      "Host: 127.0.0.1:54321",
      "Origin: http://127.0.0.1:54321",
      "Connection: keep-alive",
    ].join("\r\n");

    const rewritten = rewriteRequestHead(
      raw,
      "demo.trycloudflare.com",
      "https://demo.trycloudflare.com"
    );

    assert.ok(rewritten.includes("Host: demo.trycloudflare.com\r\n"));
    assert.ok(rewritten.includes("Origin: https://demo.trycloudflare.com\r\n"));
    assert.ok(rewritten.includes("GET /api/kernelspecs?token=abc HTTP/1.1\r\n"));
    assert.ok(rewritten.includes("Connection: close"));
  });

  it("preserves Connection: Upgrade for Jupyter WebSockets", () => {
    const raw = [
      "GET /api/kernels/123/channels?token=abc HTTP/1.1",
      "Host: 127.0.0.1:54321",
      "Upgrade: websocket",
      "Connection: Upgrade",
    ].join("\r\n");

    const rewritten = rewriteRequestHead(
      raw,
      "demo.trycloudflare.com",
      "https://demo.trycloudflare.com"
    );

    assert.ok(rewritten.includes("Host: demo.trycloudflare.com\r\n"));
    assert.ok(rewritten.includes("Connection: Upgrade"));
    assert.ok(!rewritten.includes("Connection: close"));
  });
});
