import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { validateClientPluginManifest } from "./validate-manifest";

const corpus = JSON.parse(readFileSync(new URL("../../../plugins/sdk/fixtures/api-version.json", import.meta.url), "utf8")) as {
  manifest: Record<string, unknown>;
  cases: Array<{name: string; api_version?: unknown; accepted: boolean}>;
};

describe("Shared SDK API-version manifest corpus", () => {
  for (const c of corpus.cases) {
    it(c.name, () => {
      const m = {...corpus.manifest, ...(Object.hasOwn(c, "api_version") ? {api_version: c.api_version} : {})};
      if (c.accepted) expect(validateClientPluginManifest(m).api_version).toBe(c.api_version);
      else expect(() => validateClientPluginManifest(m)).toThrow();
    });
  }
});
