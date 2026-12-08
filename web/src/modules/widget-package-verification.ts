import { ed25519 } from "@noble/curves/ed25519.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { bytesToHex, hexToBytes } from "@noble/hashes/utils.js";
import { MAX_CLIENT_MANIFEST_BYTES, validateClientPluginManifest } from "./validate-manifest";
import { MAX_PRESENTATION_BYTES, parseWidgetPresentation } from "./widget-presentation";

const FORMAT = "hypercord.widget-package.prototype/1";
export const MAX_WIDGET_PACKAGE_BYTES = 512 * 1024;
const encoder = new TextEncoder();
function deny(): never { throw new Error("Invalid signed widget package"); }
const bounded = (value: unknown, limit: number): value is string =>
  typeof value === "string" && value.length <= limit && encoder.encode(value).byteLength <= limit;
const exactHex = (value: unknown, length: number): value is string =>
  typeof value === "string" && value.length === length && /^[0-9a-f]+$/.test(value);
export interface VerifiedWidgetPackageIdentity {
  readonly moduleId: string;
  readonly moduleVersion: string;
  readonly publisherKeySha256: string;
  readonly manifestSha256: string;
  readonly artifactSha256: string;
  readonly packageSha256: string;
}
export interface VerifiedWidgetPackage {
  readonly identity: VerifiedWidgetPackageIdentity;
  readonly manifest: string;
  readonly presentation: string;
}
const digest = (raw: string) => bytesToHex(sha256(encoder.encode(raw)));

// The public key must be pinned by the trusted host independently of the
// envelope. A valid signature is not an installation grant or publisher ACL.
// Only this experimental canonical JSON envelope is supported, not archives.
export function verifyWidgetPackage(raw: string, pinnedPublicKeyHex: string): VerifiedWidgetPackage {
  if (!bounded(raw, MAX_WIDGET_PACKAGE_BYTES) || !exactHex(pinnedPublicKeyHex, 64)) deny();
  try {
    const pkg: unknown = JSON.parse(raw);
    if (!pkg || typeof pkg !== "object" || Array.isArray(pkg)) deny();
    const r = pkg as Record<string, unknown>;
    const {manifest, presentation, signature} = r;
    if (r.format !== FORMAT || !bounded(manifest, MAX_CLIENT_MANIFEST_BYTES) ||
        !bounded(presentation, MAX_PRESENTATION_BYTES) || !exactHex(signature, 128)) deny();
    // Exact reserialization rejects extra fields, duplicate keys, alternate
    // encodings and property order changes. The signed input is domain-separated.
    if (JSON.stringify({format: FORMAT, manifest, presentation, signature}) !== raw) deny();
    const key = hexToBytes(pinnedPublicKeyHex);
    const signed = encoder.encode(JSON.stringify([FORMAT, manifest, presentation]));
    if (!ed25519.verify(hexToBytes(signature), signed, key, {zip215: false})) deny();
    const clean = validateClientPluginManifest(JSON.parse(manifest));
    // Sign the exact normalized manifest that the current registry would store.
    // Unknown or silently normalized fields cannot carry extra authority.
    if (JSON.stringify(clean) !== manifest || clean.entrypoints.client?.slot !== "widget" ||
        clean.entrypoints.client?.view_type !== "declarative" || !clean.permissions?.includes("ui:rail")) deny();
    // Preserve the existing independently built pretty-printed artifact bytes.
    // This profile requires exact reserialization to reject duplicate keys.
    parseWidgetPresentation(presentation);
    if (JSON.stringify(JSON.parse(presentation), null, 2) + "\n" !== presentation) deny();
    return Object.freeze({
      identity: Object.freeze({
        moduleId: clean.id, moduleVersion: clean.version, publisherKeySha256: bytesToHex(sha256(key)),
        manifestSha256: digest(manifest), artifactSha256: digest(presentation), packageSha256: digest(raw),
      }),
      manifest, presentation,
    });
  } catch { return deny(); }
}
