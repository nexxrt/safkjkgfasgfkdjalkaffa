import React, { useSyncExternalStore } from "react";
import { WidgetFrameDrawing } from "./WidgetDrawing";
import type { PresentationFacts } from "./widget-presentation";
import type { WidgetPresentationSession } from "./widget-presentation-session";

// The caller owns the session lifetime and supplies only normalized facts.
// This generic host view does not issue approvals or expose package actions.
export function ManagedWidgetPresentation({session, facts, label}: {
  session: WidgetPresentationSession;
  facts: PresentationFacts;
  label: string;
}) {
  useSyncExternalStore(session.subscribe, session.getSnapshot, session.getSnapshot);
  const selection = session.select(facts);
  if (!selection) return null;
  return <button type="button" aria-label={label} disabled={!session.canOpen()}
    onClick={() => { session.open(); }}>
    <WidgetFrameDrawing selection={selection} />
  </button>;
}
