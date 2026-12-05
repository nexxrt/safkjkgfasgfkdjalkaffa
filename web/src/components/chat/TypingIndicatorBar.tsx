"use client";

import React, { memo } from "react";
import { formatTypingLabel } from "../../lib/typing-indicator";

export interface TypingIndicatorBarProps {
  typingNames: string[];
}

export const TypingIndicatorBar = memo(function TypingIndicatorBar({
  typingNames,
}: TypingIndicatorBarProps) {
  return (
    <div
      data-testid="typing-indicator"
      className="flex h-5 items-center gap-1.5 overflow-hidden px-4 text-xs italic text-zinc-400"
    >
      {typingNames.length > 0 && (
        <>
          <span className="inline-flex items-center gap-0.5">
            <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
            <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
            <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
          </span>
          <span>{formatTypingLabel(typingNames)}</span>
        </>
      )}
    </div>
  );
});
