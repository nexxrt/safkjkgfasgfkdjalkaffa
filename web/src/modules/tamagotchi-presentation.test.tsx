import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { describe, expect, it, vi } from "vitest";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import { normalizeVersionStr, isServerVersionNewer } from "@/module-sdk/version-display";

type Facts = {
  connected: boolean; latencyMs: number; idleSeconds: number; loadHigh: boolean;
  hasServerVersion: boolean; updateAvailable: boolean;
};
type Term = {fact: keyof Facts; op: "eq" | "gt"; value: boolean | number};
type Rule = {select: string; any: Term[][]};
type DrawingNode = {tag: string; attrs: Record<string, string>; children?: DrawingNode[]};
type Frame = {
  id: string; health: string; helmet: string; updateAvailable: boolean; bounce: boolean; nodes: DrawingNode[];
};
type Artifact = {format: string; size: {width: number; height: number; viewBox: string};
  bodyRules: Rule[]; helmetRules: Rule[]; frames: Frame[]};

const builder = fileURLToPath(new URL("../../../plugins/packages/tamagotchi/build.mjs", import.meta.url));
const build = () => execFileSync(process.execPath, [builder], {encoding: "utf8", maxBuffer: 128 * 1024});
const raw = build();
const artifact: Artifact = JSON.parse(raw);

// Test-only reference interpreter. No production consumer or trust boundary.
const tags = new Set(["rect", "polygon", "path", "g", "circle"]);
const attrs = new Set(["x", "y", "width", "height", "rx", "fill", "stroke", "strokeWidth",
  "points", "d", "strokeLinecap", "cx", "cy", "r", "data-testid"]);
function draw(n: DrawingNode, i: number): React.ReactNode {
  if (!tags.has(n.tag) || Object.keys(n.attrs).some(k => !attrs.has(k))) throw new Error("Unsupported drawing primitive");
  return React.createElement(n.tag, {key: i, ...n.attrs}, n.children?.map(draw));
}
function select(rules: Rule[], facts: Facts) {
  const match = rules.find(r => r.any.some(clause => clause.every(t => {
    const actual = facts[t.fact];
    if (t.op === "eq") return actual === t.value;
    if (t.op === "gt" && typeof actual === "number" && typeof t.value === "number") return actual > t.value;
    throw new Error("Unsupported term");
  })));
  if (!match) throw new Error("No matching rule");
  return match.select;
}
const now = 1700001000;
const variants = [
  {body: "dead", connected: false, latencyMs: 0, loadHigh: true, idleSeconds: 700},
  {body: "dead", connected: true, latencyMs: 301, loadHigh: false, idleSeconds: 0},
  {body: "hot-idle", connected: true, latencyMs: 300, loadHigh: true, idleSeconds: 601},
  {body: "hot", connected: true, latencyMs: 300, loadHigh: true, idleSeconds: 600},
  {body: "idle", connected: true, latencyMs: 1, loadHigh: false, idleSeconds: 601},
  {body: "normal", connected: true, latencyMs: 1, loadHigh: false, idleSeconds: 600},
  {body: "normal", connected: true, latencyMs: 0, loadHigh: false, idleSeconds: 0},
];
const versions = [
  {helmet: "none", client: "1.6.0", server: ""},
  {helmet: "white", client: "1.6.0", server: "v1.6.0"},
  {helmet: "white", client: "1.6.1", server: "1.6.0"},
  {helmet: "yellow", client: "1.6.0", server: "1.6.1"},
];
describe("Offline compact pet presentation artifact", () => {
  it("builds deterministic data-only output with the complete finite frame set", () => {
    expect(build()).toBe(raw);
    expect(artifact.format).toBe("hypercord.widget-presentation.prototype/1");
    expect(Buffer.byteLength(raw)).toBeLessThan(128 * 1024);
    expect(artifact.frames).toHaveLength(15);
    expect(new Set(artifact.frames.map(f => f.id)).size).toBe(15);
    for (const f of artifact.frames) f.nodes.forEach(draw);
  });
  for (const v of variants) for (const h of versions) {
    it(`matches compact source artwork for ${v.body}/${h.helmet} at ping ${v.latencyMs}, idle ${v.idleSeconds}, server ${h.server}`, () => {
      vi.spyOn(Date, "now").mockReturnValue(now * 1000);
      try {
        const facts: Facts = {connected: v.connected, latencyMs: v.latencyMs, loadHigh: v.loadHigh,
          idleSeconds: v.idleSeconds, hasServerVersion: Boolean(normalizeVersionStr(h.server)),
          updateAvailable: isServerVersionNewer(h.server, h.client)};
        const frameId = select(artifact.bodyRules, facts) + ":" + select(artifact.helmetRules, facts);
        expect(frameId).toBe(v.body + ":" + h.helmet);
        const frame = artifact.frames.find(f => f.id === frameId)!;
        const actual = renderToStaticMarkup(<TamagotchiPet compact
          lastMessageAt={v.idleSeconds === 0 ? 0 : now - v.idleSeconds}
          wsConnected={v.connected} pingMs={v.latencyMs} serverLoadHigh={v.loadHigh}
          clientVersion={h.client} serverVersion={h.server} />);
        const svg = renderToStaticMarkup(<svg {...artifact.size} className="drop-shadow" aria-hidden="true">
          {frame.nodes.map(draw)}
        </svg>);
        expect(svg).toBe(actual.match(/<svg[\s\S]*?<\/svg>/)?.[0]);
        expect(actual).toContain(`data-health="${frame.health}"`);
        expect(actual).toContain(`data-helmet="${frame.helmet}"`);
        expect(actual).toContain(`data-update-available="${frame.updateAvailable}"`);
        expect(actual.includes("animate-pet-bounce")).toBe(frame.bounce);
        expect(actual.includes('data-testid="tamagotchi-update-badge"')).toBe(frame.updateAvailable);
      } finally { vi.restoreAllMocks(); }
    });
  }
});
