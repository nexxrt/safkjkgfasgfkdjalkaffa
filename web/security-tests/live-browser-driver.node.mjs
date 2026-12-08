import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { createDriverRequest, driverTimeout } from "../e2e/live-app/webdriver-request.mjs";

test("WebDriver budgets cover driver startup and browser navigation", () => {
  assert.ok(driverTimeout("POST", "/session") > 60_000);
  assert.ok(driverTimeout("POST", "/session/test/url") > 30_000);
  assert.ok(driverTimeout("POST", "/session/test/refresh") > 30_000);
  assert.ok(driverTimeout("GET", "/status") < 5_000);
  assert.ok(driverTimeout("POST", "/session/test/element") < 30_000);
});

test("global deadline bounds requests without disabling cleanup or masking errors", {timeout: 5000}, async (t) => {
  const server = createServer((req, res) => {
    req.resume();
    if (req.method === "DELETE") {
      res.end(JSON.stringify({ value: null }));
    } else if (req.url === "/session/test/element") {
      res.statusCode = 404;
      res.end(JSON.stringify({value:{error:"no such element",message:"private fixture"}}));
    }
    // Leave the startup request pending until the client aborts it.
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => { server.closeAllConnections(); return new Promise(resolve => server.close(resolve)); });
  const root = "http://127.0.0.1:" + server.address().port;
  const controller = new AbortController();
  const request = createDriverRequest(root, controller.signal);
  assert.equal(await request("/session/test/element", "POST", {}, true), null);
  await assert.rejects(request("/session/test/element", "POST", {}), error =>
    /WebDriver POST \/session\/<id>\/element failed: no such element/.test(error.message) &&
    !error.message.includes("private fixture"));
  const seen = once(server, "request");
  const pending = request("/session", "POST", {});
  // Install the assertion before aborting the in-flight operation.
  const rejected = assert.rejects(pending, /WebDriver POST \/session failed: AbortError/);
  await seen;
  controller.abort();
  await rejected;
  assert.equal(await request("/session/test", "DELETE", undefined, false, true), null);
});
