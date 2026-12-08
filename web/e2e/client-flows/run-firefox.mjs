import { createServer } from "node:http";
import { readFile, writeFile } from "node:fs/promises";
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { extname, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import net from "node:net";
import { generateKeyPairSync } from "node:crypto";
import { signWidgetPackage } from "../../../plugins/sdk/sign-widget-package.mjs";

const here = resolve(fileURLToPath(new URL(".", import.meta.url)));
const webRoot = resolve(here, "../..");
const distRoot = resolve(webRoot, ".e2e-client-flows");
// Generate the data independently after the browser bundle is built. Only
// this isolated test server exposes the fixture; no product loader is added.
const presentation = spawnSync(process.execPath, [
  resolve(webRoot, "../plugins/packages/tamagotchi/build.mjs"), "--renderable",
], {timeout: 10_000, maxBuffer: 128 * 1024});
if (presentation.error || presentation.status !== 0 || !presentation.stdout.length) {
  throw new Error("Independent widget fixture build failed");
}
await writeFile(resolve(distRoot, "widget-presentation-fixture.json"), presentation.stdout);
// Independent signing after the test bundle build. The fixture key is ephemeral
// and is not a production trust root or a user signing credential.
const {publicKey, privateKey} = generateKeyPairSync("ed25519");
const normalizedSignedManifest = JSON.stringify({
  id: "community.signed-widget-browser", name: "Signed synthetic widget", version: "1.0.0",
  description: "", kind: "client", builtin: false, api_version: "2.0",
  icon: "puzzle", category: "custom", permissions: ["ui:rail", "telemetry:read"],
  entrypoints: {client: {slot: "widget", view_type: "declarative", title: "Signed synthetic widget"}},
});
await writeFile(resolve(distRoot, "signed-widget-fixture.json"),
  signWidgetPackage(normalizedSignedManifest, presentation.stdout.toString("utf8"), privateKey));
await writeFile(resolve(distRoot, "signed-widget-update-fixture.json"),
  signWidgetPackage(JSON.stringify({...JSON.parse(normalizedSignedManifest), version: "1.0.1"}),
    presentation.stdout.toString("utf8"), privateKey));
await writeFile(resolve(distRoot, "signed-widget-test-trust.json"),
  JSON.stringify({pinnedPublicKey: Buffer.from(publicKey.export({format:"jwk"}).x,"base64url").toString("hex")}));

const gecko =
  process.env.GECKODRIVER ||
  spawnSync("which", ["geckodriver"], { encoding: "utf8" }).stdout.trim() ||
  "/snap/bin/geckodriver";

async function reservePort() {
  const server = net.createServer();
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const port = server.address().port;
  await new Promise((resolveClose, rejectClose) =>
    server.close((error) => (error ? rejectClose(error) : resolveClose())),
  );
  return port;
}

async function fetchJson(url, options = {}) {
  const response = await fetch(url, {
    ...options,
    signal: options.signal ?? AbortSignal.timeout(15_000),
  });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) {
    throw new Error(
      `${options.method ?? "GET"} ${url} failed (${response.status}): ${JSON.stringify(body)}`,
    );
  }
  return body;
}

const mimeTypes = {
  ".css": "text/css; charset=utf-8",
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".json": "application/json; charset=utf-8",
};
const staticServer = createServer(async (request, response) => {
  try {
    const requestUrl = new URL(request.url ?? "/", "http://127.0.0.1");
    const requestedPath = requestUrl.pathname === "/" ? "/index.html" : requestUrl.pathname;
    const filePath = resolve(distRoot, `.${decodeURIComponent(requestedPath)}`);
    if (!filePath.startsWith(`${distRoot}${sep}`)) {
      response.writeHead(403).end();
      return;
    }
    const content = await readFile(filePath);
    response.writeHead(200, {
      "content-type": mimeTypes[extname(filePath)] ?? "application/octet-stream",
      "cache-control": "no-store",
    });
    response.end(content);
  } catch {
    response.writeHead(404).end();
  }
});

const staticPort = await reservePort();
staticServer.listen(staticPort, "127.0.0.1");
await once(staticServer, "listening");
const driverPort = await reservePort();
const driver = spawn(gecko, ["--host", "127.0.0.1", "--port", String(driverPort)], {
  stdio: "ignore",
});
const driverUrl = `http://127.0.0.1:${driverPort}`;
let sessionId;

try {
  let ready = false;
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (driver.exitCode !== null) {
      throw new Error(`geckodriver exited with ${driver.exitCode}`);
    }
    try {
      await fetchJson(`${driverUrl}/status`);
      ready = true;
      break;
    } catch {
      await new Promise((resolveWait) => setTimeout(resolveWait, 100));
    }
  }
  if (!ready) throw new Error("geckodriver did not become ready");

  const created = await fetchJson(`${driverUrl}/session`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      capabilities: {
        alwaysMatch: {
          browserName: "firefox",
          "moz:firefoxOptions": { args: ["-headless"] },
        },
      },
    }),
  });
  sessionId = created.value?.sessionId ?? created.sessionId;
  if (!sessionId) {
    throw new Error(`WebDriver returned no session ID: ${JSON.stringify(created)}`);
  }

  await fetchJson(`${driverUrl}/session/${sessionId}/timeouts`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ script: 60_000, pageLoad: 30_000, implicit: 0 }),
  });
  await fetchJson(`${driverUrl}/session/${sessionId}/url`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ url: `http://127.0.0.1:${staticPort}/` }),
  });

  const execution = await fetchJson(`${driverUrl}/session/${sessionId}/execute/async`, {
    signal: AbortSignal.timeout(90_000),
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      script: [
        "const done = arguments[arguments.length - 1];",
        "const wait = async () => {",
        "  for (let attempt = 0; attempt < 100; attempt += 1) {",
        "    if (window.runClientFlowsE2E) return await window.runClientFlowsE2E();",
        "    await new Promise((resolve) => setTimeout(resolve, 50));",
        "  }",
        "  throw new Error(`E2E harness did not load: ${JSON.stringify({ body: document.body.innerText, errors: window.__clientFlowsErrors })}`);",
        "};",
        "wait().then(done).catch((error) => done({ error: `${error?.message || error}\\n${error?.stack || ''}` }));",
      ].join("\n"),
      args: [],
    }),
  });
  const result = execution.value;
  if (!result || result.error || result.ok !== true) {
    throw new Error(result?.error ?? `Unexpected browser result: ${JSON.stringify(execution)}`);
  }

  await fetchJson(`${driverUrl}/session/${sessionId}/execute/sync`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ script: "window.unmountClientFlowsFixture?.();", args: [] }),
  });

  console.log(JSON.stringify({ browser: "Firefox", ...result }));
} finally {
  if (sessionId) {
    await fetchJson(`${driverUrl}/session/${sessionId}`, { method: "DELETE" }).catch(() => {});
  }
  driver.kill("SIGTERM");
  await new Promise((resolveClose) => staticServer.close(() => resolveClose()));
}
