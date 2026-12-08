/**
 * Interruptible requestAnimationFrame smooth mouse-wheel scrolling helper.
 * Preserves native trackpad inertia, pinch-zoom (ctrlKey/metaKey), horizontal wheels,
 * nested scrollable regions (code blocks, textareas, etc.), and prefers-reduced-motion.
 */

function hasScrollableAncestor(target: EventTarget | null, boundary: HTMLElement, deltaY: number): boolean {
  let el = target instanceof HTMLElement ? target : null;
  while (el && el !== boundary) {
    const style = window.getComputedStyle(el);
    const overflowY = style.overflowY;
    if ((overflowY === "auto" || overflowY === "scroll") && el.scrollHeight > el.clientHeight + 1) {
      const canScrollDown = deltaY > 0 && el.scrollTop + el.clientHeight < el.scrollHeight - 1;
      const canScrollUp = deltaY < 0 && el.scrollTop > 1;
      if (canScrollDown || canScrollUp) return true;
    }
    el = el.parentElement;
  }
  return false;
}

export function attachSmoothWheelScroll(el: HTMLElement | null): () => void {
  if (!el || typeof window === "undefined") return () => {};
  const reducedMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
  if (reducedMotion) return () => {};

  let targetScrollTop = el.scrollTop;
  let rafId = 0;

  const cancelAnimation = () => {
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
    targetScrollTop = el.scrollTop;
  };

  const step = () => {
    const current = el.scrollTop;
    const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
    targetScrollTop = Math.max(0, Math.min(maxScroll, targetScrollTop));
    const diff = targetScrollTop - current;
    if (Math.abs(diff) <= 0.75) {
      if (typeof el.scrollTo === "function") {
        try {
          el.scrollTo({ top: targetScrollTop, behavior: "instant" as ScrollBehavior });
        } catch {
          el.scrollTop = targetScrollTop;
        }
      } else {
        el.scrollTop = targetScrollTop;
      }
      rafId = 0;
      return;
    }
    const nextTop = current + diff * 0.22;
    if (typeof el.scrollTo === "function") {
      try {
        el.scrollTo({ top: nextTop, behavior: "instant" as ScrollBehavior });
      } catch {
        el.scrollTop = nextTop;
      }
    } else {
      el.scrollTop = nextTop;
    }
    rafId = requestAnimationFrame(step);
  };

  const onWheel = (e: WheelEvent) => {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey) return;
    if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
    // Let native smooth trackpad inertia handle fine sub-40px pixel-mode gestures.
    if (e.deltaMode === 0 && Math.abs(e.deltaY) < 40) {
      cancelAnimation();
      return;
    }
    const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
    if (maxScroll <= 0) return;
    if (hasScrollableAncestor(e.target, el, e.deltaY)) return;

    const deltaPx =
      e.deltaMode === 1
        ? e.deltaY * 32
        : e.deltaMode === 2
          ? e.deltaY * el.clientHeight * 0.85
          : e.deltaY;

    // Allow parent / boundary scroll if already pinned at edge and pushing further past it
    if ((el.scrollTop <= 0 && deltaPx < 0) || (el.scrollTop >= maxScroll && deltaPx > 0)) {
      cancelAnimation();
      return;
    }

    e.preventDefault();
    if (!rafId) {
      targetScrollTop = el.scrollTop;
    }
    targetScrollTop = Math.max(0, Math.min(maxScroll, targetScrollTop + deltaPx));
    if (!rafId) {
      rafId = requestAnimationFrame(step);
    }
  };

  el.addEventListener("wheel", onWheel, { passive: false });
  el.addEventListener("pointerdown", cancelAnimation, { passive: true });
  el.addEventListener("touchstart", cancelAnimation, { passive: true });

  return () => {
    cancelAnimation();
    el.removeEventListener("wheel", onWheel);
    el.removeEventListener("pointerdown", cancelAnimation);
    el.removeEventListener("touchstart", cancelAnimation);
  };
}
