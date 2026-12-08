// Experimental offline signer. The caller supplies an Ed25519 KeyObject from
// its own signing environment and a Core-normalized client manifest.
// This helper does not distribute keys, grant trust, or install packages.
import { sign } from "node:crypto";

const FORMAT = "hypercord.widget-package.prototype/1";
export function signWidgetPackage(manifest, presentation, key) {
  if (typeof manifest !== "string" || typeof presentation !== "string" ||
      key?.type !== "private" || key.asymmetricKeyType !== "ed25519") {
    throw new Error("Invalid widget signing input");
  }
  const bytes = Buffer.from(JSON.stringify([FORMAT, manifest, presentation]), "utf8");
  const signature = sign(null, bytes, key).toString("hex");
  return JSON.stringify({format: FORMAT, manifest, presentation, signature});
}
