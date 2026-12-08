// Experimental bounded presentation format. This is not package admission,
// authorization, a public SDK, or a mechanism for executing plugin code.
export const MAX_PRESENTATION_BYTES = 128 * 1024;
const MAX_FRAMES = 32;
const MAX_NODES = 512;
const MAX_DEPTH = 4;
const FORMAT = "hypercord.widget-presentation.prototype/2";
const factTypes = {
  connected: "boolean", latencyMs: "number", idleSeconds: "number", loadHigh: "boolean",
  hasServerVersion: "boolean", updateAvailable: "boolean",
} as const;
export type PresentationFactName = keyof typeof factTypes;
export type PresentationFacts = {
  [K in keyof typeof factTypes]: typeof factTypes[K] extends "boolean" ? boolean : number;
};
type Term = Readonly<{fact: keyof PresentationFacts; op: "eq" | "gt"; value: boolean | number}>;
type Rule = Readonly<{select: string; any: readonly (readonly Term[])[]}>;
type Axis = Readonly<{id: string; rules: readonly Rule[]}>;
type DrawingTag = "g" | "rect" | "circle" | "polygon" | "path";
export type DrawingNode = Readonly<{
  tag: DrawingTag; attrs: Readonly<Record<string, string>>; children?: readonly DrawingNode[];
}>;
export type DrawingFrame = Readonly<{
  id: string; motion: "none" | "bounce"; badge: boolean; nodes: readonly DrawingNode[];
}>;
export type WidgetPresentation = Readonly<{
  format: typeof FORMAT; name: string;
  size: Readonly<{width: number; height: number; viewBox: string}>;
  axes: readonly Axis[]; frames: readonly DrawingFrame[];
}>;
const validated = new WeakSet<WidgetPresentation>();

function invalid(): never { throw new Error("Invalid widget presentation"); }
function record(value: unknown, required: readonly string[], optional: readonly string[] = []): Record<string, unknown> {
  if (value === null || typeof value !== "object" || Array.isArray(value) ||
      Object.getPrototypeOf(value) !== Object.prototype) invalid();
  const r = value as Record<string, unknown>;
  if (required.some(k => !Object.hasOwn(r, k)) ||
      Object.keys(r).some(k => !required.includes(k) && !optional.includes(k))) invalid();
  return r;
}
function list(value: unknown, min: number, max: number): unknown[] {
  if (!Array.isArray(value) || value.length < min || value.length > max) invalid();
  return value;
}
function identifier(value: unknown): string {
  if (typeof value !== "string" || value !== value.trim() || !/^[a-z][a-z0-9_-]{0,63}$/.test(value)) invalid();
  return value;
}
function number(value: unknown, min: number, max: number): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value < min || value > max) invalid();
  return value;
}
function bool(value: unknown): boolean {
  if (typeof value !== "boolean") invalid();
  return value;
}
const scalar = /^-?(?:0|[1-9][0-9]{0,3})(?:\.[0-9]{1,3})?$/;
function coordinate(value: unknown, min = -4096, max = 4096): string {
  if (typeof value !== "string" || value !== value.trim() || !scalar.test(value)) invalid();
  number(Number(value), min, max);
  return value;
}
function coordinates(value: unknown, minCount: number, maxCount: number): string[] {
  if (typeof value !== "string" || value.length > 512 || value !== value.trim() ||
      !/^[0-9., -]+$/.test(value) || /^,|,$|, *,/.test(value)) invalid();
  const values = value.trim().split(/[ ,]+/);
  if (values.length < minCount || values.length > maxCount) invalid();
  return values.map(v => coordinate(v));
}
function pathData(value: unknown): string {
  // Explicit uppercase commands and bounded decimal coordinates only.
  // No CSS, URLs, arcs, implicit repetitions or unbounded path segments.
  if (typeof value !== "string" || value.length > 512 || value !== value.trim() ||
      !/^[MLCQZ0-9., -]+$/.test(value) || /, *,|, *[MLCQZ]|[MLCQZ] *,|,$/.test(value)) invalid();
  const tokens = value.replace(/([MLCQZ])/g, " $1 ").trim().split(/[ ,]+/);
  if (tokens[0] !== "M") invalid();
  const arity = {M: 2, L: 2, C: 6, Q: 4, Z: 0} as const;
  let commands = 0;
  for (let i = 0; i < tokens.length;) {
    const cmd = tokens[i++];
    if (!Object.hasOwn(arity, cmd) || ++commands > 32) invalid();
    const count = arity[cmd as keyof typeof arity];
    if (i + count > tokens.length) invalid();
    for (let j = 0; j < count; j++) coordinate(tokens[i++]);
  }
  return value;
}
const geometry: Record<Exclude<DrawingTag, "g">, readonly string[]> = {
  rect: ["x", "y", "width", "height"], circle: ["cx", "cy", "r"],
  polygon: ["points"], path: ["d"],
};
const paint = ["fill", "stroke", "strokeWidth", "strokeLinecap"];
function parseNode(value: unknown, depth: number, budget: {nodes: number}): DrawingNode {
  if (depth > MAX_DEPTH || ++budget.nodes > MAX_NODES) invalid();
  const r = record(value, ["tag", "attrs"], ["children"]);
  const tag = r.tag;
  if (tag === "g") {
    record(r.attrs, []);
    return Object.freeze({tag, attrs: Object.freeze({}), children: Object.freeze(
      list(r.children, 1, 32).map(n => parseNode(n, depth + 1, budget)),
    )});
  }
  if (typeof tag !== "string" || !Object.hasOwn(geometry, tag) || Object.hasOwn(r, "children")) invalid();
  const shape = tag as Exclude<DrawingTag, "g">;
  const a = record(r.attrs, geometry[shape], [...paint, ...(shape === "rect" ? ["rx"] : [])]);
  const attrs: Record<string, string> = {};
  for (const [k, v] of Object.entries(a)) {
    if (k === "fill" || k === "stroke") {
      if (typeof v !== "string" || v !== v.trim() || !/^(?:none|#[0-9a-fA-F]{6})$/.test(v)) invalid();
      attrs[k] = v;
    } else if (k === "strokeLinecap") {
      if (v !== "round" && v !== "butt" && v !== "square") invalid();
      attrs[k] = v;
    } else if (k === "d") attrs[k] = pathData(v);
    else if (k === "points") {
      if (coordinates(v, 6, 32).length % 2 !== 0) invalid();
      attrs[k] = v as string;
    } else {
      attrs[k] = coordinate(v, ["width", "height", "r", "rx", "strokeWidth"].includes(k) ? 0 : -4096,
        k === "strokeWidth" ? 16 : 4096);
    }
  }
  return Object.freeze({tag: shape, attrs: Object.freeze(attrs)});
}
function parseTerm(value: unknown): Term {
  const r = record(value, ["fact", "op", "value"]);
  if (typeof r.fact !== "string" || !Object.hasOwn(factTypes, r.fact)) invalid();
  const fact = r.fact as keyof PresentationFacts;
  if (r.op !== "eq" && r.op !== "gt") invalid();
  if (factTypes[fact] === "boolean") {
    if (r.op !== "eq") invalid();
    return Object.freeze({fact, op: r.op, value: bool(r.value)});
  }
  return Object.freeze({fact, op: r.op, value: number(r.value, 0, 1_000_000_000)});
}
function parseAxis(value: unknown): Axis {
  const r = record(value, ["id", "rules"]);
  const selects = new Set<string>();
  const rules = list(r.rules, 1, 8);
  const parsed = rules.map((value, i) => {
    const rule = record(value, ["select", "any"]);
    const select = identifier(rule.select);
    if (selects.has(select)) invalid();
    selects.add(select);
    const any = list(rule.any, 1, 4).map(clause => {
      const terms = list(clause, 0, 6).map(parseTerm);
      if (new Set(terms.map(t => t.fact)).size !== terms.length) invalid();
      return Object.freeze(terms);
    });
    const fallback = any.length === 1 && any[0].length === 0;
    if (i === rules.length - 1 ? !fallback : any.some(c => c.length === 0)) invalid();
    return Object.freeze({select, any: Object.freeze(any)});
  });
  return Object.freeze({id: identifier(r.id), rules: Object.freeze(parsed)});
}
export function parseWidgetPresentation(raw: string): WidgetPresentation {
  if (typeof raw !== "string" || raw.length > MAX_PRESENTATION_BYTES ||
      new TextEncoder().encode(raw).byteLength > MAX_PRESENTATION_BYTES) invalid();
  let decoded: unknown;
  try { decoded = JSON.parse(raw); } catch { invalid(); }
  const r = record(decoded, ["format", "name", "size", "axes", "frames"]);
  if (r.format !== FORMAT) invalid();
  const s = record(r.size, ["width", "height", "viewBox"]);
  const width = number(s.width, 8, 128), height = number(s.height, 8, 128);
  if (!Number.isInteger(width) || !Number.isInteger(height)) invalid();
  const vb = coordinates(s.viewBox, 4, 4);
  if (Number(vb[2]) < 1 || Number(vb[3]) < 1) invalid();
  const axes = list(r.axes, 1, 3).map(parseAxis);
  if (new Set(axes.map(a => a.id)).size !== axes.length) invalid();
  let expected = [""];
  for (const a of axes) {
    if (expected.length * a.rules.length > MAX_FRAMES) invalid();
    expected = expected.flatMap(prefix => a.rules.map(rule => prefix ? prefix + ":" + rule.select : rule.select));
  }
  const remaining = new Set(expected);
  const budget = {nodes: 0};
  const frames = list(r.frames, expected.length, expected.length).map(value => {
    const f = record(value, ["id", "motion", "badge", "nodes"]);
    if (typeof f.id !== "string" || !remaining.delete(f.id) ||
        (f.motion !== "none" && f.motion !== "bounce")) invalid();
    return Object.freeze({id: f.id, motion: f.motion, badge: bool(f.badge),
      nodes: Object.freeze(list(f.nodes, 1, 32).map(n => parseNode(n, 1, budget)))});
  });
  const result: WidgetPresentation = Object.freeze({format: FORMAT, name: identifier(r.name),
    size: Object.freeze({width, height, viewBox: vb.join(" ")}),
    axes: Object.freeze(axes), frames: Object.freeze(frames)});
  validated.add(result);
  return result;
}
export function requiredPresentationFacts(presentation: WidgetPresentation): readonly PresentationFactName[] {
  if (!validated.has(presentation)) invalid();
  return Object.freeze(Array.from(new Set(presentation.axes.flatMap(a =>
    a.rules.flatMap(r => r.any.flatMap(clause => clause.map(term => term.fact)))))).sort());
}
export function ownsWidgetFrame(presentation: WidgetPresentation, frame: DrawingFrame): boolean {
  return validated.has(presentation) && presentation.frames.includes(frame);
}
export function selectWidgetFrame(presentation: WidgetPresentation, facts: PresentationFacts): DrawingFrame {
  if (!validated.has(presentation)) invalid();
  const r = record(facts, Object.keys(factTypes));
  // Copy checked values once. The evaluator never re-reads caller properties.
  const checked = Object.fromEntries(Object.entries(factTypes).map(([key, type]) =>
    [key, type === "boolean" ? bool(r[key]) : number(r[key], 0, 1_000_000_000)])) as PresentationFacts;
  const id = presentation.axes.map(a => a.rules.find(rule => rule.any.some(clause =>
    clause.every(t => t.op === "eq" ? checked[t.fact] === t.value :
      (checked[t.fact] as number) > (t.value as number))))!.select).join(":");
  return presentation.frames.find(f => f.id === id)!;
}
