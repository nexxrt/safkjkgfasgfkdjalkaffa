import { verifyWidgetPackage, type VerifiedWidgetPackageIdentity } from "./widget-package-verification";
import type { ModuleManifest } from "./contracts";

// Persist content and installation generation together in the existing local
// registry record. The stored key is integrity metadata, never a trust root.
export interface WidgetPackageInstallation {
  readonly envelope: string;
  readonly publicKey: string;
  readonly generation: string;
}
export interface WidgetPackageInstallRequest {
  readonly accountId: string;
  readonly operation: "install" | "update";
  readonly identity: VerifiedWidgetPackageIdentity;
  readonly generation: string;
  readonly previousVersion: string | null;
}
export type WidgetPackageInstallPolicy = (request: WidgetPackageInstallRequest) => boolean;
const versionPattern = /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/;
export function isStableWidgetVersion(version: string): boolean {
  return version.length <= 64 && versionPattern.test(version) && version.trim() === version;
}
export function isNewerWidgetVersion(candidate: string, previous: string): boolean {
  if (!isStableWidgetVersion(candidate) || !isStableWidgetVersion(previous)) return false;
  const a = candidate.split("."), b = previous.split(".");
  for (let i=0; i<3; i++) {
    if (a[i] === b[i]) continue;
    return a[i].length === b[i].length ? a[i] > b[i] : a[i].length > b[i].length;
  }
  return false;
}
export function validateWidgetInstallManifest(manifest: ModuleManifest): void {
  // The initial data-only installation profile has no generic action or
  // storage authority, dependency resolution, or executable adapter.
  if (!isStableWidgetVersion(manifest.version) ||
      manifest.permissions?.some(p => p !== "ui:rail" && p !== "telemetry:read") ||
      manifest.entrypoints.client?.actions?.length || manifest.dependencies?.length) {
    throw new Error("Unsupported signed widget installation");
  }
}
export function restoreWidgetInstallation(value: unknown, manifest: ModuleManifest): WidgetPackageInstallation {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid widget installation");
  const r = value as Record<string, unknown>;
  if (Object.keys(r).length !== 3 || typeof r.envelope !== "string" ||
      typeof r.publicKey !== "string" || typeof r.generation !== "string" ||
      !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(r.generation) ||
      r.generation.length !== 36) throw new Error("Invalid widget installation");
  const pkg = verifyWidgetPackage(r.envelope, r.publicKey);
  validateWidgetInstallManifest(manifest);
  if (pkg.manifest !== JSON.stringify(manifest)) throw new Error("Invalid widget installation");
  return Object.freeze({envelope:r.envelope, publicKey:r.publicKey, generation:r.generation});
}
