import React from "react";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import { BUILTIN_MODULE_IDS, type ClientModuleAdapter } from "@/modules/contracts";

// Deliberate temporary product assembly dependency, not an independent package loader.
export function createTamagotchiAdapter(openMonitor: () => void): ClientModuleAdapter {
  return {
    id: BUILTIN_MODULE_IDS.TAMAGOTCHI,
    getContributions(state, ctx) {
      const snapshot = ctx.widgetSnapshot;
      if (!snapshot) return {moduleId: state.module_id};
      return {
        moduleId: state.module_id,
        widgets: [{
          id: "monitor", moduleId: state.module_id, slot: "rail-footer",
          onOpen: openMonitor, mobile: {label: "Монитор", icon: "activity"},
          render: (onOpen) => <TamagotchiPet compact
            lastMessageAt={snapshot.lastMessageAt}
            wsConnected={snapshot.connected}
            pingMs={snapshot.latencyMs}
            serverLoadHigh={snapshot.loadHigh}
            clientVersion={snapshot.clientVersion}
            serverVersion={snapshot.serverVersion}
            ramPercent={snapshot.ramPercent}
            onClick={onOpen} />,
        }],
      };
    },
  };
}
