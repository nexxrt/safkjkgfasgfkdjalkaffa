// Match the driver and browser command budgets rather than cutting every
// request off after ten seconds. GeckoDriver can wait 60s for Marionette;
// leave room for the handshake. Navigation has a 30s pageLoad timeout.
export function driverTimeout(method, path) {
  if (method === "POST" && path === "/session") return 75_000;
  if (method === "POST" && /^\/session\/[^/]+\/(url|refresh)$/.test(path)) return 35_000;
  if (method === "GET" && path === "/status") return 2_000;
  return 15_000;
}

export function createDriverRequest(driverUrl, runSignal) {
  return async function request(path, method = "GET", data, allowMissing = false, cleanup = false) {
    const timeout = driverTimeout(method, path);
    const commandSignal = AbortSignal.timeout(timeout);
    const signal = cleanup ? commandSignal : AbortSignal.any([commandSignal, runSignal]);
    const label = "WebDriver " + method + " " + path.replace(/\/session\/[^/]+/, "/session/<id>");
    let res, result;
    try {
      res = await fetch(driverUrl + path, {
        method, headers:{"content-type":"application/json"},
        body:data === undefined ? undefined : JSON.stringify(data), signal,
      });
      result = await res.json();
    } catch (error) {
      // Do not dump request/response data: commands can carry credentials.
      throw new Error(label + " failed: " + error.name);
    }
    if (allowMissing && result.value?.error === "no such element") return null;
    if (!res.ok || result.value?.error) throw new Error(label + " failed: " + (result.value?.error || res.status));
    return result.value;
  };
}
