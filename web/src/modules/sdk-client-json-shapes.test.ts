import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { validateClientPluginManifest } from "./validate-manifest";

const corpus = JSON.parse(readFileSync(new URL("../../../plugins/sdk/fixtures/client-json-shapes.json", import.meta.url), "utf8")) as {
  cases: Array<{name: string; manifest: Record<string, unknown>; accepted: boolean}>;
};
describe("Shared client manifest JSON shapes", () => {
  for (const c of corpus.cases) {
    it(c.name, () => {
      if (c.accepted) {
        const manifest = validateClientPluginManifest(c.manifest);
        expect(manifest.id).toBe(c.manifest.id);
        expect(validateClientPluginManifest(manifest)).toEqual(manifest);
      } else {
        expect(() => validateClientPluginManifest(c.manifest)).toThrow();
      }
    });
  }
});
