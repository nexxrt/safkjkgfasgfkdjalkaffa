import React from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { TamagotchiPet } from "../../src/components/TamagotchiPet";
import { WidgetDrawing } from "../../src/modules/WidgetDrawing";
import { parseWidgetPresentation, selectWidgetFrame, type PresentationFacts } from "../../src/modules/widget-presentation";
import { normalizeVersionStr, isServerVersionNewer } from "../../src/module-sdk/version-display";

export async function runWidgetPresentationFlow(): Promise<string[]> {
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const response = await fetch("/widget-presentation-fixture.json");
  if (!response.ok || !response.headers.get("content-type")?.startsWith("application/json")) {
    throw new Error("Independent presentation response missing");
  }
  const raw = await response.text();
  const presentation = parseWidgetPresentation(raw);
  const cases = [
    {connected: true, latencyMs: 300, loadHigh: false, idleSeconds: 0, server: ""},
    {connected: true, latencyMs: 300, loadHigh: true, idleSeconds: 603, server: "1.6.1"},
    {connected: true, latencyMs: 301, loadHigh: true, idleSeconds: 603, server: "1.6.0"},
    {connected: false, latencyMs: 0, loadHigh: false, idleSeconds: 0, server: "1.6.1"},
    {connected: true, latencyMs: 20, loadHigh: false, idleSeconds: 603, server: "1.6.0"},
    {connected: true, latencyMs: 20, loadHigh: false, idleSeconds: 0, server: "1.6.0"},
  ];
  try {
    for (const c of cases) {
      const client = "1.6.0";
      const normalized: PresentationFacts = {connected: c.connected, latencyMs: c.latencyMs,
        loadHigh: c.loadHigh, idleSeconds: c.idleSeconds,
        hasServerVersion: Boolean(normalizeVersionStr(c.server)),
        updateAvailable: isServerVersionNewer(c.server, client)};
      flushSync(() => root.render(<>
        <div data-drawing="reference"><TamagotchiPet compact
          wsConnected={c.connected} pingMs={c.latencyMs} serverLoadHigh={c.loadHigh}
          lastMessageAt={c.idleSeconds ? Math.floor(Date.now()/1000)-c.idleSeconds : 0}
          clientVersion={client} serverVersion={c.server}/></div>
        <div data-drawing="generic"><WidgetDrawing presentation={presentation} facts={normalized}/></div>
      </>));
      const reference = host.querySelector('[data-drawing="reference"] svg');
      const drawing = host.querySelector('[data-drawing="generic"] svg');
      if (!reference || !drawing) throw new Error("Missing actual SVG");
      const clone = reference.cloneNode(true) as SVGElement;
      clone.querySelectorAll("[data-testid]").forEach(n => n.removeAttribute("data-testid"));
      if (!drawing.isEqualNode(clone)) throw new Error("SVG DOM differs from compact reference");
      const a = reference.getBoundingClientRect(), b = drawing.getBoundingClientRect();
      if (a.width !== b.width || a.height !== b.height || b.width !== 26 || b.height !== 28) {
        throw new Error("Drawing geometry mismatch");
      }
      const frame = selectWidgetFrame(presentation, normalized);
      const pet = reference.closest("button")!;
      if (frame.badge !== (pet.getAttribute("data-update-available") === "true") ||
          (frame.motion === "bounce") !== Boolean(pet.querySelector(".animate-pet-bounce"))) {
        throw new Error("Drawing state selection mismatch");
      }
    }
    const invalid = JSON.parse(raw);
    invalid.frames[0].nodes[0].attrs.fill = "url(#other)";
    let denied = false;
    try { parseWidgetPresentation(JSON.stringify(invalid)); } catch { denied = true; }
    if (!denied) throw new Error("Browser accepted unsupported paint reference");
    if (host.querySelector('[data-drawing="generic"] [fill^="url"]')) throw new Error("Unsupported paint reached DOM");
    return ["widget-presentation-independent-fetch", "widget-presentation-dom-geometry", "widget-presentation-malformed-denied"];
  } finally { root.unmount(); host.remove(); }
}
