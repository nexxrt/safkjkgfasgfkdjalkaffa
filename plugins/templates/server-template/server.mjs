/**
 * Minimal zero-dependency Node.js webhook handler for HyperCord server/hybrid plugins.
 * Verifies X-HyperCord-Timestamp + X-HyperCord-Signature (HMAC-SHA256) with timingSafeEqual.
 *
 * Run:
 *   WEBHOOK_SECRET="change-me" PORT=8787 node plugins/templates/server-template/server.mjs
 */

import crypto from "node:crypto";
import http from "node:http";

const PORT = Number(process.env.PORT || 8787);
const WEBHOOK_SECRET = process.env.WEBHOOK_SECRET || "";
const MAX_SKEW_SECONDS = 300;

function verifySignature(rawBody, timestampHeader, signatureHeader) {
  if (!WEBHOOK_SECRET) return true; // Set WEBHOOK_SECRET in production!
  const ts = Number(timestampHeader);
  if (!Number.isFinite(ts) || Math.abs(Math.floor(Date.now() / 1000) - ts) > MAX_SKEW_SECONDS) {
    return false;
  }
  const expected =
    "sha256=" +
    crypto.createHmac("sha256", WEBHOOK_SECRET).update(`${timestampHeader}.${rawBody}`).digest("hex");
  const a = Buffer.from(expected, "utf8");
  const b = Buffer.from(String(signatureHeader || ""), "utf8");
  return a.length === b.length && crypto.timingSafeEqual(a, b);
}

const server = http.createServer((req, res) => {
  if (req.method !== "POST") {
    res.writeHead(405, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "method_not_allowed" }));
    return;
  }
  const chunks = [];
  let total = 0;
  req.on("data", (chunk) => {
    total += chunk.length;
    if (total > 256 * 1024) {
      res.writeHead(413, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: "payload_too_large" }));
      req.destroy();
      return;
    }
    chunks.push(chunk);
  });
  req.on("end", () => {
    const rawBody = Buffer.concat(chunks).toString("utf8");
    const tsHeader = req.headers["x-hypercord-timestamp"];
    const sigHeader = req.headers["x-hypercord-signature"];
    if (!verifySignature(rawBody, String(tsHeader || ""), String(sigHeader || ""))) {
      res.writeHead(401, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: "invalid_signature" }));
      return;
    }
    let body = {};
    try {
      body = JSON.parse(rawBody || "{}");
    } catch {
      res.writeHead(400, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: "invalid_json" }));
      return;
    }

    const action = String(body.action || "");
    const payload = body.payload && typeof body.payload === "object" ? body.payload : {};
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(
      JSON.stringify({
        ok: true,
        handled_action: action,
        actor: body.actor?.username || "unknown",
        echo_keys: Object.keys(payload),
        ts: Math.floor(Date.now() / 1000),
      }),
    );
  });
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`HyperCord plugin webhook listening on http://127.0.0.1:${PORT}`);
});
