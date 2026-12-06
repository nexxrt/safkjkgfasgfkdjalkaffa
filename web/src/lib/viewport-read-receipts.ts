export interface MessageViewportRect {
  seq: number;
  top: number;
  bottom: number;
}

/**
 * Computes the highest message seq that is physically visible inside the scroll container viewport.
 * Fixes Kanban bug 001664f7: messages below the fold must NEVER be marked read while the reader
 * is scrolled up reading older messages or when the tab is hidden.
 */
export function computeVisibleReadSeq(
  items: Iterable<MessageViewportRect>,
  viewportTop: number,
  viewportBottom: number,
  documentVisible: boolean,
  minVisiblePx = 8,
): number {
  if (!documentVisible) return 0;
  if (viewportBottom <= viewportTop) return 0;
  let maxVisibleSeq = 0;
  for (const item of items) {
    if (item.seq <= 0) continue;
    const overlapTop = Math.max(item.top, viewportTop);
    const overlapBottom = Math.min(item.bottom, viewportBottom);
    const visibleHeight = overlapBottom - overlapTop;
    if (visibleHeight >= minVisiblePx && item.seq > maxVisibleSeq) {
      maxVisibleSeq = item.seq;
    }
  }
  return maxVisibleSeq;
}

/**
 * Scans rendered `[data-message-seq]` DOM nodes inside a scroll container and returns
 * the highest physically visible seq inside the container's bounding box.
 */
export function computeFeedVisibleReadSeq(feedEl: HTMLElement | null): number {
  if (!feedEl || typeof document === "undefined" || document.hidden) return 0;
  const feedRect = feedEl.getBoundingClientRect();
  if (feedRect.height <= 0) return 0;
  const nodes = feedEl.querySelectorAll<HTMLElement>("[data-message-seq]");
  const rects: MessageViewportRect[] = [];
  for (let i = 0; i < nodes.length; i += 1) {
    const el = nodes[i];
    const seq = Number(el.dataset.messageSeq);
    if (!Number.isFinite(seq) || seq <= 0) continue;
    const r = el.getBoundingClientRect();
    rects.push({ seq, top: r.top, bottom: r.bottom });
  }
  return computeVisibleReadSeq(rects, feedRect.top, feedRect.bottom, !document.hidden);
}
