import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  JOIN_CODE_PREFIX,
  buildJupyterServerUri,
  computeClockOffsetMs,
  decodeJoinCode,
  formatRemaining,
  getAdjustedRemainingMs,
  isExpired,
} from "../joincode";

const VALID_TOKEN = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

function makeCode(obj: Record<string, unknown>): string {
  return JOIN_CODE_PREFIX + Buffer.from(JSON.stringify(obj), "utf8").toString("base64url");
}

describe("decodeJoinCode", () => {
  it("decodes a valid HTTPS Join Code", () => {
    const code = makeCode({
      url: "https://solar-pine-1234.trycloudflare.com/",
      token: VALID_TOKEN,
      gpu: "RTX 4060",
      expiresAt: "2030-01-01T00:00:00Z",
    });
    const decoded = decodeJoinCode(`  ${code}  `);
    assert.equal(decoded.url, "https://solar-pine-1234.trycloudflare.com");
    assert.equal(decoded.token, VALID_TOKEN);
    assert.equal(decoded.gpu, "RTX 4060");
    assert.equal(decoded.expiresAt, "2030-01-01T00:00:00Z");
  });

  it("allows localhost HTTP for local testing", () => {
    const code = makeCode({
      url: "http://127.0.0.1:18888",
      token: VALID_TOKEN,
      gpu: "RTX 4060",
      expiresAt: "2030-01-01T00:00:00Z",
    });
    assert.equal(decodeJoinCode(code).url, "http://127.0.0.1:18888");
  });

  it("rejects bad prefix, non-HTTPS remote URL, short token, and invalid expiry", () => {
    assert.throws(() => decodeJoinCode("BAD-abc"), /must start with/);
    assert.throws(() => decodeJoinCode("GPUB-"), /empty/);
    assert.throws(
      () =>
        decodeJoinCode(
          makeCode({
            url: "http://evil.example.com",
            token: VALID_TOKEN,
            gpu: "RTX 4060",
            expiresAt: "2030-01-01T00:00:00Z",
          })
        ),
      /https:\/\//
    );
    assert.throws(
      () =>
        decodeJoinCode(
          makeCode({
            url: "https://a.trycloudflare.com",
            token: "short",
            gpu: "RTX 4060",
            expiresAt: "2030-01-01T00:00:00Z",
          })
        ),
      /security policy/
    );
    assert.throws(
      () =>
        decodeJoinCode(
          makeCode({
            url: "https://a.trycloudflare.com",
            token: VALID_TOKEN,
            gpu: "RTX 4060",
            expiresAt: "not-a-timestamp",
          })
        ),
      /expiresAt/
    );
  });
});

describe("expiry and formatting helpers", () => {
  it("checks expiry accurately", () => {
    const now = Date.parse("2026-12-25T12:00:00Z");
    assert.equal(isExpired("2026-12-25T12:01:00Z", now), false);
    assert.equal(isExpired("2026-12-25T12:00:00Z", now), true);
    assert.equal(isExpired("2026-12-25T11:59:00Z", now), true);
  });

  it("formats remaining time nicely", () => {
    assert.equal(formatRemaining(0), "00:00 left");
    assert.equal(formatRemaining(-1000), "00:00 left");
    assert.equal(formatRemaining(2 * 3600_000 + 58 * 60_000), "02:58 left");
    assert.equal(formatRemaining(4 * 60_000 + 9_000), "04:09 left");
  });

  it("builds Jupyter URI with encoded token", () => {
    const uri = buildJupyterServerUri({
      url: "https://a.trycloudflare.com",
      token: VALID_TOKEN,
      gpu: "RTX 4060",
      expiresAt: "2030-01-01T00:00:00Z",
    });
    assert.equal(uri, `https://a.trycloudflare.com/?token=${VALID_TOKEN}`);
  });

  it("compensates for client/server clock skew via HTTP Date header", () => {
    const localNow = Date.parse("2026-12-25T12:00:00Z");
    const serverDate = "Fri, 25 Dec 2026 12:10:00 GMT"; // server is +10m ahead
    const offset = computeClockOffsetMs(serverDate, localNow);
    assert.equal(offset, 10 * 60_000);
    assert.equal(computeClockOffsetMs(undefined, localNow), 0);
    assert.equal(computeClockOffsetMs("not-a-date", localNow), 0);

    // Expires at 12:15 UTC -> with +10m offset, only 5m actually remain (not 15m).
    const rem = getAdjustedRemainingMs("2026-12-25T12:15:00Z", offset, localNow);
    assert.equal(rem, 5 * 60_000);
  });
});
