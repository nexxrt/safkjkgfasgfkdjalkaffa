// Offline data-only presentation prototype. No Core imports or runtime loader.
const node = (tag, attrs, children) => ({
  tag, attrs, ...(children ? {children} : {}),
});
const path = (d, stroke, strokeWidth, fill) => node("path", {
  d, stroke, strokeWidth, ...(fill ? {fill} : {}), strokeLinecap: "round",
});
const bodies = [
  {id: "dead", fill: "#18181b", health: "dead", face: "dead", bounce: false},
  {id: "hot-idle", fill: "#ef4444", health: "hot", face: "idle", bounce: false},
  {id: "hot", fill: "#ef4444", health: "hot", face: "normal", bounce: true},
  {id: "idle", fill: "#64748b", health: "ok", face: "idle", bounce: false},
  {id: "normal", fill: "#818cf8", health: "ok", face: "normal", bounce: true},
];
const helmets = ["none", "white", "yellow"];

function helmet(kind) {
  if (kind === "none") return [];
  const yellow = kind === "yellow";
  return [node("g", {"data-testid": "tamagotchi-helmet"}, [
    node("path", {d: "M10 13 C10 5.5, 30 5.5, 30 13 Z",
      fill: yellow ? "#facc15" : "#f8fafc", stroke: yellow ? "#a16207" : "#94a3b8", strokeWidth: "1.2"}),
    node("path", {d: "M18 6.5 L22 6.5 L21.5 12.5 L18.5 12.5 Z",
      fill: yellow ? "#fef08a" : "#e2e8f0"}),
    node("rect", {x: "7.5", y: "12", width: "25", height: "3", rx: "1.5",
      fill: yellow ? "#eab308" : "#e2e8f0", stroke: yellow ? "#a16207" : "#64748b", strokeWidth: "1"}),
  ])];
}
function face(kind) {
  if (kind === "dead") return [
    path("M12 20 L17 25 M17 20 L12 25", "#f4f4f5", "2.2"),
    path("M23 20 L28 25 M28 20 L23 25", "#f4f4f5", "2.2"),
    path("M15 31 L25 31", "#f4f4f5", "2"),
  ];
  if (kind === "idle") return [
    path("M12 22 L16 24 M16 22 L12 24", "#0f172a", "2"),
    path("M24 22 L28 24 M28 22 L24 24", "#0f172a", "2"),
    path("M15 31 Q20 27 25 31", "#0f172a", "2", "none"),
  ];
  return [
    node("circle", {cx: "14", cy: "23", r: "2.2", fill: "#0f172a"}),
    node("circle", {cx: "26", cy: "23", r: "2.2", fill: "#0f172a"}),
    path("M16 29 Q20 33 24 29", "#0f172a", "2", "none"),
  ];
}
const frames = bodies.flatMap(body => helmets.map(hat => ({
  id: body.id + ":" + hat,
  health: body.health,
  helmet: hat,
  updateAvailable: hat === "yellow",
  bounce: body.bounce,
  nodes: [
    node("rect", {x: "6", y: "12", width: "28", height: "24", rx: "10", fill: body.fill,
      stroke: body.face === "dead" ? "#52525b" : "none", strokeWidth: "1.5"}),
    node("polygon", {points: "9,16 13,7 17,14", fill: body.fill}),
    node("polygon", {points: "31,16 27,7 23,14", fill: body.fill}),
    ...helmet(hat), ...face(body.face),
  ],
})));

// Ordered, finite selectors over normalized presentation facts. The final
// empty conjunction is the fallback. No expressions, code or arbitrary action.
const eq = (fact, value) => ({fact, op: "eq", value});
const gt = (fact, value) => ({fact, op: "gt", value});
const artifact = {
  format: "hypercord.widget-presentation.prototype/1",
  name: "tamagotchi-compact",
  size: {width: 26, height: 28, viewBox: "0 0 40 44"},
  bodyRules: [
    {select: "dead", any: [[eq("connected", false)], [gt("latencyMs", 300)]]},
    {select: "hot-idle", any: [[eq("loadHigh", true), gt("idleSeconds", 600)]]},
    {select: "hot", any: [[eq("loadHigh", true)]]},
    {select: "idle", any: [[gt("idleSeconds", 600)]]},
    {select: "normal", any: [[]]},
  ],
  helmetRules: [
    {select: "none", any: [[eq("hasServerVersion", false)]]},
    {select: "yellow", any: [[eq("updateAvailable", true)]]},
    {select: "white", any: [[]]},
  ],
  frames,
};
// Preserve the original offline prototype and its digest. The renderable
// experiment deliberately uses a different, generic, versioned data shape.
function drawing(n) {
  const { "data-testid": _test, ...attrs } = n.attrs;
  return {tag: n.tag, attrs, ...(n.children ? {children: n.children.map(drawing)} : {})};
}
const renderable = () => ({
  format: "hypercord.widget-presentation.prototype/2",
  name: artifact.name,
  size: artifact.size,
  axes: [
    {id: "body", rules: artifact.bodyRules},
    {id: "head", rules: artifact.helmetRules},
  ],
  frames: frames.map(f => ({
    id: f.id,
    motion: f.bounce ? "bounce" : "none",
    badge: f.updateAvailable,
    nodes: f.nodes.map(drawing),
  })),
});
const args = process.argv.slice(2);
if (args.length > 1 || (args.length === 1 && args[0] !== "--renderable")) {
  throw new Error("Usage: node build.mjs [--renderable]");
}
process.stdout.write(JSON.stringify(args.length ? renderable() : artifact, null, 2) + "\n");
