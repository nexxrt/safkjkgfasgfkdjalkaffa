export function normalizeVersionStr(v?: string): string {
  return (v ?? "").trim().replace(/^v/i, "");
}

/** Compares two SemVer strings ("1.6.1" > "1.6.0" -> 1, equal -> 0, older -> -1). */
export function compareSemver(a: string, b: string): number {
  const pa = normalizeVersionStr(a)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const pb = normalizeVersionStr(b)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const len = Math.max(pa.length, pb.length, 3);
  for (let i = 0; i < len; i++) {
    const va = pa[i] ?? 0;
    const vb = pb[i] ?? 0;
    if (va !== vb) return va > vb ? 1 : -1;
  }
  return 0;
}

export function isServerVersionNewer(serverVersion?: string, clientVersion?: string): boolean {
  const normServer = normalizeVersionStr(serverVersion);
  const normClient = normalizeVersionStr(clientVersion);
  if (!normServer || !normClient) return false;
  return compareSemver(normServer, normClient) > 0;
}
