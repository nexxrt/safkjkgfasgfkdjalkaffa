import React, { useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { useModules } from "../../src/modules/registry";
import type { ClientModuleAdapter, ModuleState } from "../../src/modules/contracts";

export async function runModuleContributionFlow(): Promise<string[]> {
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const id = "community.browser-lifecycle";
  const module: ModuleState = {
    module_id: id, kind: "client", version: "1.0.0", builtin: false,
    enabled: true, status: "active", settings: {},
    manifest: {
      id, name: "Synthetic browser module", kind: "client", version: "1.0.0",
      api_version: "2.0", permissions: ["ui:rail", "ui:command_palette"],
      entrypoints: {client: {slot: "modal", view_type: "declarative"}},
    },
  };
  let opens = 0;
  let retained: (() => void) | undefined;
  let fail = true;
  let release!: () => void;
  const activation = new Promise<void>((resolve) => { release = resolve; });
  const apiFetch = async () => ({modules: [module]});
  const adapter: ClientModuleAdapter = {
    id,
    async onActivate() {
      if (fail) { await activation; throw new Error("Synthetic activation failure"); }
    },
    getContributions(state) {
      return {
        moduleId: id,
        rail: {moduleId: id, icon: "puzzle", label: state.manifest.name,
               viewTitle: state.manifest.name, onOpen: () => { opens++; }},
      };
    },
  };
  const adapters = [adapter];
  function Fixture() {
    const [token, setToken] = useState<string | null>("browser-session");
    const runtime = useModules({token, apiFetch, adapters});
    const contributions = useMemo(() => runtime.resolveContributions({isAdmin: false}), [runtime.resolveContributions]);
    const rail = contributions[0]?.rail;
    useEffect(() => {
      if (rail && !retained) retained = rail.onOpen;
    }, [rail]);
    return <div data-lifecycle={runtime.adapterStates[id] || "idle"}>
      {rail && <button data-qa="contribution" onClick={rail.onOpen}>{rail.label}</button>}
      <button data-qa="disable" onClick={() => runtime.setModuleLocallyDisabled(id, true)}>Disable</button>
      <button data-qa="enable" onClick={() => runtime.setModuleLocallyDisabled(id, false)}>Enable</button>
      <button data-qa="retry" onClick={() => { fail = false; void runtime.refreshModules(); }}>Retry</button>
      <button data-qa="logout" onClick={() => setToken(null)}>Logout</button>
      <button data-qa="retained" onClick={() => retained?.()}>Invoke old action</button>
    </div>;
  }
  const waitFor = async (check: () => boolean, label: string) => {
    const end = performance.now() + 5000;
    while (performance.now() < end) {
      if (check()) return;
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    }
    throw new Error("Module contribution fixture timed out: " + label);
  };
  const button = (name: string) => host.querySelector<HTMLButtonElement>(`[data-qa="${name}"]`);
  const click = (name: string) => {
    const element = button(name);
    if (!element) throw new Error("Missing module fixture control: " + name);
    element.click();
  };
  const lifecycle = () => host.firstElementChild?.getAttribute("data-lifecycle");
  const requireCount = (expected: number) => {
    if (opens !== expected) throw new Error(`Module action count ${opens}, expected ${expected}`);
  };
  try {
    root.render(<Fixture />);
    await waitFor(() => lifecycle() === "activating", "activating");
    if (button("contribution")) throw new Error("Activating adapter contributed");
    release();
    await waitFor(() => lifecycle() === "failed", "failed");
    if (button("contribution")) throw new Error("Failed adapter contributed");
    click("retry");
    await waitFor(() => lifecycle() === "active" && !!button("contribution") && !!retained, "active");
    click("contribution"); requireCount(1);
    click("disable");
    await waitFor(() => lifecycle() === "idle" && !button("contribution"), "disabled");
    click("retained"); requireCount(1);
    click("enable");
    await waitFor(() => lifecycle() === "active" && !!button("contribution"), "enabled");
    click("retained"); requireCount(1);
    click("contribution"); requireCount(2);
    click("logout");
    await waitFor(() => lifecycle() === "idle" && !button("contribution"), "logged out");
    click("retained"); requireCount(2);
    return ["module-contribution-activation", "module-contribution-disable-reenable", "module-contribution-logout"];
  } finally {
    release();
    root.unmount();
    host.remove();
  }
}
