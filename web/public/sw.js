/**
 * HyperCord Static-Only Offline Shell Service Worker.
 * SECURITY INVARIANT:
 * - Strictly NETWORK-ONLY for /api/*, /mcp, /ws, /healthz, and all non-GET requests.
 * - NEVER caches authentication tokens, E2EE keys, ciphertext, messages, or file blobs.
 * - Caches ONLY immutable static frontend assets (/_next/static/*, icons, worklets).
 */
const STATIC_CACHE = "hypercord-static-shell-v1";
const PRECACHE_ASSETS = [
  "/favicon.svg",
  "/manifest.webmanifest",
  "/e2ee-worker.js",
  "/rnnoise-worklet.js",
];

function isNeverCachePath(pathname) {
  return (
    pathname.startsWith("/api/") ||
    pathname === "/api" ||
    pathname.startsWith("/mcp") ||
    pathname.startsWith("/ws") ||
    pathname === "/healthz"
  );
}

function isImmutableHashedAsset(pathname) {
  return pathname.startsWith("/_next/static/");
}

function isNetworkFirstAsset(pathname) {
  return (
    pathname === "/favicon.svg" ||
    pathname === "/manifest.webmanifest" ||
    pathname === "/e2ee-worker.js" ||
    pathname === "/rnnoise-worklet.js"
  );
}

function isStaticAssetPath(pathname) {
  return isImmutableHashedAsset(pathname) || isNetworkFirstAsset(pathname);
}

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(STATIC_CACHE)
      .then((cache) => cache.addAll(PRECACHE_ASSETS))
      .catch(() => {})
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(keys.filter((k) => k !== STATIC_CACHE).map((k) => caches.delete(k))),
      )
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (isNeverCachePath(url.pathname)) return;
  if (!isStaticAssetPath(url.pathname)) return;

  if (isNetworkFirstAsset(url.pathname)) {
    // Unhashed worklets/manifest use network-first so updates take effect immediately,
    // falling back to cache only when offline.
    event.respondWith(
      fetch(req)
        .then((resp) => {
          if (resp && resp.ok && resp.type === "basic") {
            const clone = resp.clone();
            caches.open(STATIC_CACHE).then((c) => c.put(req, clone)).catch(() => {});
          }
          return resp;
        })
        .catch(() => caches.match(req)),
    );
    return;
  }

  event.respondWith(
    caches.match(req).then((cached) => {
      if (cached) return cached;
      return fetch(req).then((resp) => {
        if (resp && resp.ok && resp.type === "basic") {
          const clone = resp.clone();
          caches.open(STATIC_CACHE).then((c) => c.put(req, clone)).catch(() => {});
        }
        return resp;
      });
    }),
  );
});
