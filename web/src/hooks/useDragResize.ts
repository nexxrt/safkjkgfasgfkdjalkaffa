"use client";

import { useCallback, useEffect, useRef } from "react";

/**
 * Registers temporary window mousemove/mouseup listeners for a drag gesture
 * and guarantees listener cleanup on pointer release or component unmount.
 */
export function useDragResize() {
  const cleanupRef = useRef<(() => void) | null>(null);

  const stop = useCallback(() => {
    if (cleanupRef.current) {
      cleanupRef.current();
      cleanupRef.current = null;
    }
  }, []);

  useEffect(() => stop, [stop]);

  const startDrag = useCallback(
    (onMove: (ev: MouseEvent) => void, onEnd?: () => void) => {
      stop();
      const handleMove = (ev: MouseEvent) => onMove(ev);
      const handleUp = () => {
        stop();
        onEnd?.();
      };
      cleanupRef.current = () => {
        window.removeEventListener("mousemove", handleMove);
        window.removeEventListener("mouseup", handleUp);
      };
      window.addEventListener("mousemove", handleMove);
      window.addEventListener("mouseup", handleUp);
    },
    [stop],
  );

  return startDrag;
}
