import React from "react";
import { ownsWidgetFrame, selectWidgetFrame, type DrawingNode, type PresentationFacts, type WidgetPresentation } from "./widget-presentation";

import type { WidgetPresentationSelection } from "./widget-presentation-capability";

function draw(n: DrawingNode, index: number): React.ReactNode {
  return React.createElement(n.tag, {key: index, ...n.attrs}, n.children?.map(draw));
}

// Only an object branded by the bounded parser can be drawn. No module ID
// dispatch, HTML, external resource, script, style or event-handler input.
export function WidgetDrawing({presentation, facts}: {
  presentation: WidgetPresentation;
  facts: PresentationFacts;
}) {
  return <WidgetFrameDrawing selection={{presentation, frame: selectWidgetFrame(presentation, facts)}} />;
}

// The host can render the selected frame without carrying the input facts.
export function WidgetFrameDrawing({selection}: {selection: WidgetPresentationSelection}) {
  const {presentation, frame} = selection;
  if (!ownsWidgetFrame(presentation, frame)) throw new Error("Invalid widget frame");
  return <svg {...presentation.size} className="drop-shadow" aria-hidden="true">
    {frame.nodes.map(draw)}
  </svg>;
}
