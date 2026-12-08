import { readFileSync } from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { describe, expect, it } from "vitest";

interface FakeResponse {
  ok: boolean;
  type: string;
  body: string;
  clone: () => FakeResponse;
}

function makeResp(body: string, ok = true, type = "basic"): FakeResponse {
  return {
    ok,
    type,
    body,
    clone: () => makeResp(body, ok, type),
  };
}

function loadServiceWorkerHarness(fetchImpl: (req: { url: string; method: string }) => Promise<FakeResponse>) {
  const swSource = readFileSync(path.resolve(process.cwd(), "public/sw.js"), "utf8");
  const listeners = new Map<string, (ev: unknown) => void>();
  const cacheStores = new Map<string, Map<string, FakeResponse>>();

  const getStore = (name: string) => {
    let st = cacheStores.get(name);
    if (!st) {
      st = new Map();
      cacheStores.set(name, st);
    }
    return st;
  };

  const caches = {
    open: async (name: string) => {
      const st = getStore(name);
      return {
        addAll: async (urls: string[]) => {
          for (const u of urls) st.set(`https://hc.nexxrt.com${u}`, makeResp(`precached:${u}`));
        },
        put: async (req: { url: string }, resp: FakeResponse) => {
          st.set(req.url, resp);
        },
      };
    },
    match: async (req: { url: string }) => {
      for (const st of cacheStores.values()) {
        if (st.has(req.url)) return st.get(req.url);
      }
      return undefined;
    },
    keys: async () => Array.from(cacheStores.keys()),
    delete: async (name: string) => cacheStores.delete(name),
  };

  let skippedWaiting = false;
  let claimedClients = false;
  const selfObj = {
    location: { origin: "https://hc.nexxrt.com" },
    addEventListener: (type: string, cb: (ev: unknown) => void) => listeners.set(type, cb),
    skipWaiting: async () => {
      skippedWaiting = true;
    },
    clients: {
      claim: async () => {
        claimedClients = true;
      },
    },
  };

  vm.runInNewContext(swSource, {
    self: selfObj,
    caches,
    fetch: fetchImpl,
    URL,
  });

  return {
    listeners,
    cacheStores,
    get skippedWaiting() {
      return skippedWaiting;
    },
    get claimedClients() {
      return claimedClients;
    },
  };
}

describe("PWA Static-Only Service Worker security & caching invariants (public/sw.js)", () => {
  it("NEVER intercepts or caches /api/*, /mcp, /ws, /healthz, POST requests, or cross-origin URLs", async () => {
    const sw = loadServiceWorkerHarness(async (req) => makeResp(`net:${req.url}`));

    const forbiddenRequests = [
      { method: "GET", url: "https://hc.nexxrt.com/api/messages?channel_id=general" },
      { method: "GET", url: "https://hc.nexxrt.com/api/files/blob-123" },
      { method: "GET", url: "https://hc.nexxrt.com/api" },
      { method: "GET", url: "https://hc.nexxrt.com/mcp" },
      { method: "GET", url: "https://hc.nexxrt.com/mcp/events" },
      { method: "GET", url: "https://hc.nexxrt.com/ws" },
      { method: "GET", url: "https://hc.nexxrt.com/healthz" },
      { method: "GET", url: "https://hc.nexxrt.com/" },
      { method: "POST", url: "https://hc.nexxrt.com/_next/static/chunk.js" },
      { method: "GET", url: "https://evil.example/_next/static/chunk.js" },
    ];

    for (const req of forbiddenRequests) {
      let responded = false;
      sw.listeners.get("fetch")?.({
        request: req,
        respondWith: () => {
          responded = true;
        },
      });
      expect(responded, `SW must NOT intercept ${req.method} ${req.url}`).toBe(false);
    }
  });

  it("caches immutable /_next/static/* cache-first and rejects non-ok/opaque responses", async () => {
    let fetchCalls = 0;
    const sw = loadServiceWorkerHarness(async (req) => {
      fetchCalls += 1;
      if (req.url.includes("opaque")) return makeResp("x", true, "opaque");
      if (req.url.includes("err500")) return makeResp("err", false, "basic");
      return makeResp(`net:${req.url}`);
    });

    const invokeFetch = async (url: string) => {
      let respPromise: Promise<FakeResponse> | null = null;
      sw.listeners.get("fetch")?.({
        request: { method: "GET", url },
        respondWith: (p: Promise<FakeResponse>) => {
          respPromise = p;
        },
      });
      expect(respPromise).not.toBeNull();
      return await respPromise!;
    };

    const r1 = await invokeFetch("https://hc.nexxrt.com/_next/static/chunks/main.js");
    expect(r1.body).toContain("net:");
    expect(fetchCalls).toBe(1);

    // Wait a tick for async cache.put
    await new Promise((r) => setTimeout(r, 10));
    const r2 = await invokeFetch("https://hc.nexxrt.com/_next/static/chunks/main.js");
    expect(r2.body).toContain("net:");
    expect(fetchCalls).toBe(1); // served from cache!

    // Opaque & 500 must NOT be cached
    await invokeFetch("https://hc.nexxrt.com/_next/static/chunks/opaque.js");
    await invokeFetch("https://hc.nexxrt.com/_next/static/chunks/err500.js");
    await new Promise((r) => setTimeout(r, 10));
    const store = sw.cacheStores.get("hypercord-static-shell-v1");
    expect(store?.has("https://hc.nexxrt.com/_next/static/chunks/opaque.js")).toBe(false);
    expect(store?.has("https://hc.nexxrt.com/_next/static/chunks/err500.js")).toBe(false);
  });

  it("uses network-first for unhashed workers (/rnnoise-worklet.js, /e2ee-worker.js) with offline cache fallback", async () => {
    let online = true;
    const sw = loadServiceWorkerHarness(async (req) => {
      if (!online) throw new Error("offline");
      return makeResp(`fresh:${req.url}`);
    });

    const waitInstall = async () => {
      let p: Promise<unknown> | null = null;
      sw.listeners.get("install")?.({ waitUntil: (pr: Promise<unknown>) => (p = pr) });
      await p;
    };
    await waitInstall();
    expect(sw.skippedWaiting).toBe(true);

    const invokeFetch = async (url: string) => {
      let respPromise: Promise<FakeResponse> | null = null;
      sw.listeners.get("fetch")?.({
        request: { method: "GET", url },
        respondWith: (p: Promise<FakeResponse>) => {
          respPromise = p;
        },
      });
      return await respPromise!;
    };

    // Online: returns fresh network copy (does not stay stuck on old precached version!)
    const freshResp = await invokeFetch("https://hc.nexxrt.com/rnnoise-worklet.js");
    expect(freshResp.body).toBe("fresh:https://hc.nexxrt.com/rnnoise-worklet.js");

    // Offline: cleanly falls back to cached copy
    online = false;
    await new Promise((r) => setTimeout(r, 10));
    const offlineResp = await invokeFetch("https://hc.nexxrt.com/rnnoise-worklet.js");
    expect(offlineResp.body).toBe("fresh:https://hc.nexxrt.com/rnnoise-worklet.js");

    // Activate cleans stale cache buckets
    sw.cacheStores.set("hypercord-static-shell-v0-stale", new Map());
    let actP: Promise<unknown> | null = null;
    sw.listeners.get("activate")?.({ waitUntil: (pr: Promise<unknown>) => (actP = pr) });
    await actP;
    expect(sw.claimedClients).toBe(true);
    expect(sw.cacheStores.has("hypercord-static-shell-v0-stale")).toBe(false);
    expect(sw.cacheStores.has("hypercord-static-shell-v1")).toBe(true);
  });
});
