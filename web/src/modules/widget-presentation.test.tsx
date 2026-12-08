import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { describe, expect, it, vi } from "vitest";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import { normalizeVersionStr, isServerVersionNewer } from "@/module-sdk/version-display";
import { MAX_PRESENTATION_BYTES, parseWidgetPresentation, selectWidgetFrame, type PresentationFacts } from "./widget-presentation";
import { WidgetDrawing } from "./WidgetDrawing";

const builder = fileURLToPath(new URL("../../../plugins/packages/tamagotchi/build.mjs", import.meta.url));
const raw = execFileSync(process.execPath, [builder, "--renderable"], {encoding: "utf8", maxBuffer: 128 * 1024});
// Mutable JSON copies are test inputs, never handed to the renderer directly.
const fixture = () => JSON.parse(raw);
const facts: PresentationFacts = {connected: true, latencyMs: 300, idleSeconds: 600, loadHigh: false,
  hasServerVersion: true, updateAvailable: false};

describe("Bounded widget presentation parser", () => {
  it("accepts the independently built artifact, freezes it recursively and selects a complete frame", () => {
    const p = parseWidgetPresentation(raw);
    expect(p.frames).toHaveLength(15);
    expect(Object.isFrozen(p)).toBe(true);
    expect(Object.isFrozen(p.axes[0].rules[0].any[0][0])).toBe(true);
    expect(Object.isFrozen(p.frames[0].nodes[0].attrs)).toBe(true);
    expect(Object.isFrozen(p.frames)).toBe(true);
    expect(selectWidgetFrame(p, facts).id).toBe("normal:white");
    expect(() => selectWidgetFrame(fixture(), facts)).toThrow("Invalid widget presentation");
    expect(() => selectWidgetFrame({...p}, facts)).toThrow("Invalid widget presentation");
  });
  it("is generic, including an unrelated one-axis presentation without any pet-specific state", () => {
    const p = parseWidgetPresentation(JSON.stringify({
      format: "hypercord.widget-presentation.prototype/2", name: "simple-status",
      size: {width: 16, height: 16, viewBox: "0 0 16 16"},
      axes: [{id: "status", rules: [
        {select: "off", any: [[{fact: "connected", op: "eq", value: false}]]},
        {select: "on", any: [[]]},
      ]}],
      frames: ["off", "on"].map(id => ({
        id, motion: "none", badge: false,
        nodes: [{tag: "circle", attrs: {cx: "8", cy: "8", r: "4", fill: id === "on" ? "#00ff00" : "#ff0000"}}],
      })),
    }));
    expect(selectWidgetFrame(p, facts).id).toBe("on");
    expect(selectWidgetFrame(p, {...facts, connected: false}).id).toBe("off");
    expect(renderToStaticMarkup(<WidgetDrawing presentation={p} facts={facts}/>)).toContain('fill="#00ff00"');
  });
  it("denies malformed JSON, unknown format, oversized UTF-8 bytes and invalid caller facts", () => {
    for (const raw of ["{", "null", "[]", "true", JSON.stringify({...fixture(), format: "other"}),
      " ".repeat(MAX_PRESENTATION_BYTES + 1), '"'+ "é".repeat(MAX_PRESENTATION_BYTES / 2) + '"']) {
      expect(() => parseWidgetPresentation(raw)).toThrow("Invalid widget presentation");
    }
    const p = parseWidgetPresentation(raw);
    for (const bad of [{...facts, connected: "true"}, {...facts, latencyMs: Infinity},
      {...facts, idleSeconds: -1}, {...facts, extra: true}, {...facts, updateAvailable: null}]) {
      expect(() => selectWidgetFrame(p, bad as PresentationFacts)).toThrow("Invalid widget presentation");
    }
  });
  it("accepts exactly the byte budget and rejects one additional byte", () => {
    const bytes = Buffer.byteLength(raw);
    expect(bytes).toBeLessThan(MAX_PRESENTATION_BYTES);
    const padded = raw + " ".repeat(MAX_PRESENTATION_BYTES - bytes);
    expect(parseWidgetPresentation(padded).frames).toHaveLength(15);
    expect(() => parseWidgetPresentation(padded + " ")).toThrow("Invalid widget presentation");
  });
  it("accepts 512 bounded nodes and rejects 513 without exceeding the byte budget", () => {
    const a = fixture();
    a.axes = [{id:"one", rules: [
      {select:"a", any: [[{fact:"connected",op:"eq",value:false}]]},
      {select:"b", any: [[]]},
    ]}];
    const leaf = {tag:"circle",attrs:{cx:"1",cy:"1",r:"1"}};
    const group = (count: number) => ({tag:"g",attrs:{},children:Array.from({length:count},()=>leaf)});
    // 2 frames * 8 groups * (1 group + 31 leaves) = 512 nodes.
    a.frames = ["a","b"].map(id => ({id,motion:"none",badge:false,nodes:Array.from({length:8},()=>group(31))}));
    const full = JSON.stringify(a);
    expect(Buffer.byteLength(full)).toBeLessThan(MAX_PRESENTATION_BYTES);
    expect(parseWidgetPresentation(full).frames).toHaveLength(2);
    a.frames[0].nodes[0].children.push(leaf);
    const excess = JSON.stringify(a);
    expect(Buffer.byteLength(excess)).toBeLessThan(MAX_PRESENTATION_BYTES);
    expect(() => parseWidgetPresentation(excess)).toThrow("Invalid widget presentation");
  });
  it("accepts four node levels but rejects a fifth", () => {
    const a = fixture();
    let n = a.frames[0].nodes[0];
    for(let i=0;i<3;i++) n={tag:"g",attrs:{},children:[n]};
    a.frames[0].nodes[0]=n;
    expect(parseWidgetPresentation(JSON.stringify(a)).frames).toHaveLength(15);
    a.frames[0].nodes[0]={tag:"g",attrs:{},children:[n]};
    expect(() => parseWidgetPresentation(JSON.stringify(a))).toThrow("Invalid widget presentation");
  });
  const mutations: Array<[string, (a: ReturnType<typeof fixture>) => void]> = [
    ["unknown root field", a => { a.callback = "anything"; }],
    ["unsafe size", a => { a.size.width = 129; }],
    ["fractional size", a => { a.size.height = 9.5; }],
    ["empty viewBox", a => { a.size.viewBox = "0 0 0 40"; }],
    ["unbounded viewBox", a => { a.size.viewBox = "0 0 5000 40"; }],
    ["missing frame", a => { a.frames.pop(); }],
    ["duplicate frame", a => { a.frames[1] = a.frames[0]; }],
    ["unknown frame", a => { a.frames[0].id = "unrelated"; }],
    ["duplicate axis", a => { a.axes[1].id = a.axes[0].id; }],
    ["too many axes", a => { a.axes.push(a.axes[0], a.axes[0]); }],
    ["too many combinations", a => { a.axes.push({id: "extra", rules: [
      {select: "a", any: [[{fact: "connected", op: "eq", value: true}]]},
      {select: "b", any: [[{fact: "loadHigh", op: "eq", value: true}]]},
      {select: "c", any: [[]]},
    ]}); }],
    ["duplicate selection", a => { a.axes[0].rules[1].select = a.axes[0].rules[0].select; }],
    ["missing fallback", a => { a.axes[0].rules.at(-1).any = [[{fact: "connected", op: "eq", value: true}]]; }],
    ["premature fallback", a => { a.axes[0].rules[0].any = [[]]; }],
    ["unknown fact", a => { a.axes[0].rules[0].any[0][0].fact = "token"; }],
    ["unknown operator", a => { a.axes[0].rules[0].any[0][0].op = "call"; }],
    ["wrong predicate type", a => { a.axes[0].rules[0].any[0][0].value = "false"; }],
    ["boolean comparison", a => { a.axes[0].rules[0].any[0][0].op = "gt"; }],
    ["duplicate fact in clause", a => { a.axes[0].rules[0].any[0].push(a.axes[0].rules[0].any[0][0]); }],
    ["unsupported element", a => { a.frames[0].nodes[0].tag = "foreignObject"; }],
    ["external image", a => { a.frames[0].nodes[0].tag = "image"; }],
    ["external href", a => { a.frames[0].nodes[0].attrs.href = "https://example.invalid/a"; }],
    ["event property", a => { a.frames[0].nodes[0].attrs.onClick = "anything"; }],
    ["style property", a => { a.frames[0].nodes[0].attrs.style = "color:red"; }],
    ["raw markup property", a => { a.frames[0].nodes[0].attrs.dangerouslySetInnerHTML = {__html: "text"}; }],
    ["arbitrary test attribute", a => { a.frames[0].nodes[0].attrs["data-testid"] = "fake"; }],
    ["prototype attribute", a => { Object.defineProperty(a.frames[0].nodes[0].attrs, "__proto__", {value: {}, enumerable: true}); }],
    ["paint reference", a => { a.frames[0].nodes[0].attrs.fill = "url(#other)"; }],
    ["unbounded stroke", a => { a.frames[0].nodes[0].attrs.strokeWidth = "99"; }],
    ["negative width", a => { a.frames[0].nodes[0].attrs.width = "-1"; }],
    ["missing geometry", a => { delete a.frames[0].nodes[0].attrs.width; }],
    ["wrong scalar type", a => { a.frames[0].nodes[0].attrs.x = 6; }],
    ["invalid polygon", a => { a.frames[0].nodes[1].attrs.points = "0,0 1,1 2"; }],
    ["invalid path", a => { a.frames[0].nodes.push({tag: "path", attrs: {d: "M0 0 C1 1"}}); }],
    ["trailing coordinate newline", a => { a.frames[0].nodes[0].attrs.x = "6\n"; }],
    ["repeated polygon separator", a => { a.frames[0].nodes[1].attrs.points = "0,0 1,,1 2,2"; }],
    ["repeated path separator", a => { a.frames[0].nodes.push({tag:"path",attrs:{d:"M0 0 L1,,1"}}); }],
    ["implicit path repeats", a => { a.frames[0].nodes.push({tag: "path", attrs: {d: "M0 0 1 1"}}); }],
    ["unsupported path command", a => { a.frames[0].nodes.push({tag: "path", attrs: {d: "M0 0 A1 1 0 0 0 2 2"}}); }],
    ["excessive path segments", a => { a.frames[0].nodes.push({tag: "path", attrs: {d: "M0 0 " + "L1 1 ".repeat(32)}}); }],
    ["shape children", a => { a.frames[0].nodes[0].children = []; }],
    ["group attribute", a => { a.frames[0].nodes[0] = {tag: "g", attrs: {transform: "translate(1 1)"}, children: [a.frames[0].nodes[0]]}; }],
    ["deep group", a => { for (let i=0; i<5; i++) a.frames[0].nodes[0] = {tag: "g", attrs: {}, children: [a.frames[0].nodes[0]]}; }],
    ["total node budget", a => {
      const n = {tag: "circle", attrs: {cx:"1", cy:"1", r:"1"}};
      a.frames.forEach((f: {nodes: unknown[]}) => {f.nodes = Array.from({length: 32}, () => ({tag:"g",attrs:{},children:[n]}));});
    }],
    ["unknown animation", a => { a.frames[0].motion = "custom"; }],
    ["wrong badge type", a => { a.frames[0].badge = 1; }],
  ];
  for (const [label, mutate] of mutations) it("rejects " + label, () => {
    const a = fixture(); mutate(a);
    expect(() => parseWidgetPresentation(JSON.stringify(a))).toThrow("Invalid widget presentation");
  });
});

describe("Generic drawing parity with existing compact pet", () => {
  const cases = [
    [false, 0, true, 700], [true, 301, false, 0], [true, 300, true, 601],
    [true, 300, true, 600], [true, 1, false, 601], [true, 1, false, 600], [true, 0, false, 0],
  ] as const;
  const versions = [["1.6.0", ""], ["1.6.0", "v1.6.0"], ["1.6.1", "1.6.0"], ["1.6.0", "1.6.1"]];
  const p = parseWidgetPresentation(raw);
  for (const [connected, latencyMs, loadHigh, idleSeconds] of cases)
    for (const [client, server] of versions) {
      it(`matches compact drawing at ${connected}/${latencyMs}/${loadHigh}/${idleSeconds}/${client}/${server}`, () => {
        const now = 1700001000;
        vi.spyOn(Date, "now").mockReturnValue(now * 1000);
        try {
          const facts: PresentationFacts = {connected, latencyMs, loadHigh, idleSeconds,
            hasServerVersion: Boolean(normalizeVersionStr(server)), updateAvailable: isServerVersionNewer(server, client)};
          const actual = renderToStaticMarkup(<TamagotchiPet compact wsConnected={connected}
            pingMs={latencyMs} serverLoadHigh={loadHigh} lastMessageAt={idleSeconds ? now-idleSeconds : 0}
            clientVersion={client} serverVersion={server}/>);
          // The generic drawing deliberately never accepts package-controlled test attributes.
          const svg = actual.match(/<svg[\s\S]*?<\/svg>/)?.[0].replace(' data-testid="tamagotchi-helmet"', "");
          expect(renderToStaticMarkup(<WidgetDrawing presentation={p} facts={facts}/>)).toBe(svg);
          const frame = selectWidgetFrame(p, facts);
          expect(frame.motion === "bounce").toBe(actual.includes("animate-pet-bounce"));
          expect(frame.badge).toBe(actual.includes('data-testid="tamagotchi-update-badge"'));
        } finally { vi.restoreAllMocks(); }
      });
    }
});
