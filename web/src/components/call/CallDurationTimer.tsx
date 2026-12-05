"use client";

import React, { memo, useEffect, useState } from "react";
import { formatDuration } from "../../lib/app-types";

export interface CallDurationTimerProps {
  callStatus: "idle" | "calling" | "ringing" | "connected";
  callConnectedAt: number | null;
}

/**
 * Owns the 1-second call duration interval locally to prevent root re-renders.
 */
export const CallDurationTimer = memo(function CallDurationTimer({
  callStatus,
  callConnectedAt,
}: CallDurationTimerProps) {
  const [elapsedSec, setElapsedSec] = useState(0);

  useEffect(() => {
    if (callStatus !== "connected" || !callConnectedAt) {
      setElapsedSec(0);
      return;
    }
    const tick = () => setElapsedSec(Math.max(0, Math.floor((Date.now() - callConnectedAt) / 1000)));
    tick();
    const id = setInterval(tick, 1000);
    return () => clearInterval(id);
  }, [callStatus, callConnectedAt]);

  if (callStatus !== "connected") return null;

  return (
    <span
      data-testid="call-timer"
      className="rounded bg-zinc-800/90 px-2 py-0.5 font-mono text-xs font-semibold text-emerald-300"
    >
      {formatDuration(elapsedSec)}
    </span>
  );
});
