"use client";

import { useCallback, useEffect, useRef, useState } from "react";

export const LAYOUT_SIZES_STORAGE_KEY = "hypercord.layout-sizes.v1";

export type LayoutSizesMap = Record<string, number>;

export function clampLayoutSize(value: number, lo: number, hi: number): number {
  const safeLo = Math.min(lo, hi);
  return Math.max(safeLo, Math.min(hi, value));
}

export function sanitizeLayoutSizes(raw: unknown): LayoutSizesMap {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const out: LayoutSizesMap = {};
  for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
    if (typeof v === "number" && Number.isFinite(v) && v > 0 && v <= 2500) {
      out[k] = v;
    }
  }
  return out;
}

export function computeSideBounds(opts: {
  isDM: boolean;
  viewportWidth: number;
  railWidth: number;
  navWidth: number;
  navClosed: boolean;
  chatFloor?: number;
}): [number, number] {
  const floor = opts.chatFloor ?? 380;
  const minW = opts.isDM ? 245 : 181;
  const maxCap = opts.isDM ? 436 : 390;
  const available = opts.viewportWidth - opts.railWidth - (opts.navClosed ? 0 : opts.navWidth) - floor;
  const hi = Math.min(maxCap, available);
  return [Math.min(minW, hi), hi];
}

export function loadSavedLayoutSizes(): LayoutSizesMap {
  if (typeof window === "undefined") return {};
  try {
    const raw = localStorage.getItem(LAYOUT_SIZES_STORAGE_KEY);
    if (!raw) return {};
    return sanitizeLayoutSizes(JSON.parse(raw));
  } catch {
    return {};
  }
}

export function saveLayoutSizes(sizes: LayoutSizesMap): void {
  if (typeof window === "undefined") return;
  try {
    localStorage.setItem(LAYOUT_SIZES_STORAGE_KEY, JSON.stringify(sizes));
  } catch {}
}

interface GripSpec {
  id: string;
  read: () => number;
  factor: number;
  bounds: () => [number, number];
  dialog?: HTMLDialogElement | null;
  anchor?: (() => void) | null;
}

interface HandleRecord {
  el: HTMLDivElement;
  spec: () => GripSpec;
  cleanup: () => void;
}

interface ActiveDrag {
  handle: HandleRecord;
  spec: GripSpec;
  pointerId: number;
  coord: number;
  start: number;
  startValue: number | undefined;
  had: boolean;
  moved: boolean;
  followBottom: boolean;
}

/**
 * Exact v14 resizable layout controller (`HC-08`).
 * Attaches accessible `role="separator"` grips to shell panes, composer draft,
 * inline call surface, Files & Settings splitters, and Studio dialogs / PiP window.
 * Preserves desktop vs mobile drawer widths independently and clamps central chat floor.
 */
export function useResizableLayout(shellRef: React.RefObject<HTMLDivElement | null>, depsKey: string) {
  const sizesRef = useRef<LayoutSizesMap>({});
  const resetAllFnRef = useRef<() => void>(() => {});
  const [resetNotice, setResetNotice] = useState(
    "Потяните границу. Двойной щелчок возвращает исходный размер.",
  );

  const resetAllLayoutSizes = useCallback(() => {
    resetAllFnRef.current();
    setResetNotice("Исходные размеры восстановлены.");
  }, []);

  useEffect(() => {
    const shell = shellRef.current;
    if (!shell || typeof window === "undefined") return;

    let sizes: LayoutSizesMap = loadSavedLayoutSizes();
    sizesRef.current = sizes;

    const mobileMq = window.matchMedia("(max-width:760px)");
    const handles: HandleRecord[] = [];
    const attachedDialogs = new WeakSet<HTMLDialogElement>();
    const attachedSplitters = new WeakSet<Element>();
    let drag: ActiveDrag | null = null;
    let rafId = 0;

    const getPanes = () => ({
      rail: shell.querySelector<HTMLElement>(":scope > .rail"),
      nav: shell.querySelector<HTMLElement>("#sidebar"),
      roster: shell.querySelector<HTMLElement>("#team-pane"),
      stage: shell.querySelector<HTMLElement>(".stage"),
      scroller: shell.querySelector<HTMLElement>(".scroll"),
      composer: shell.querySelector<HTMLElement>("#composer"),
      draft: shell.querySelector<HTMLTextAreaElement>("#draft"),
      call: shell.querySelector<HTMLElement>("#call-inline"),
      files: document.querySelector<HTMLElement>("#files-dialog .files-split"),
      settings: document.querySelector<HTMLElement>("#settings-dialog .settings-layout"),
    });

    const getDialogs = () => Array.from(document.querySelectorAll<HTMLDialogElement>("dialog.studio-window"));

    const round1 = (v: number) => Math.round(v * 10) / 10;

    const apply = () => {
      const panes = getPanes();
      for (const name of ["rail", "nav", "nav-mobile", "roster", "dm", "draft", "call", "files", "settings"]) {
        const host =
          name === "files"
            ? panes.files
            : name === "settings"
              ? panes.settings
              : shell;
        if (!host) continue;
        if (sizes[name] != null) {
          host.style.setProperty(`--size-${name}`, `${sizes[name]}${name === "files" ? "%" : "px"}`);
        } else {
          host.style.removeProperty(`--size-${name}`);
        }
      }
      shell.toggleAttribute("data-sized-draft", sizes.draft != null);
      const draftBudget = Math.max(0, Math.min(window.innerHeight * 0.28, sizes.draft || 0) - 40);
      shell.style.setProperty("--draft-budget", `${draftBudget}px`);

      for (const d of getDialogs()) {
        for (const axis of ["width", "height"] as const) {
          const val = sizes[`${d.id}.${axis}`];
          d.toggleAttribute(`data-layout-${axis}`, val != null);
          if (val != null) d.style.setProperty(`--layout-${axis}`, `${val}px`);
          else d.style.removeProperty(`--layout-${axis}`);
        }
      }
    };

    const update = () => {
      const panes = getPanes();
      if (panes.call && !panes.call.hidden) {
        shell.style.setProperty("--call-row-effective", `${panes.call.offsetHeight}px`);
      } else {
        shell.style.removeProperty("--call-row-effective");
      }
      for (const id of ["files-dialog", "settings-dialog"]) {
        const d = document.getElementById(id) as HTMLDialogElement | null;
        if (d?.open) {
          d.toggleAttribute("data-layout-narrow", d.clientWidth < (id === "files-dialog" ? 520 : 540));
        }
      }
      for (const h of handles) {
        if (!h.el.isConnected || !h.el.getClientRects().length) continue;
        const s = h.spec();
        const cur = s.read();
        if (!Number.isFinite(cur) || cur < 1) continue;
        const [lo, hi] = s.bounds();
        h.el.setAttribute("aria-valuemin", String(Math.round(Math.min(lo, cur))));
        h.el.setAttribute("aria-valuemax", String(Math.round(Math.max(hi, cur))));
        h.el.setAttribute("aria-valuenow", String(Math.round(cur)));
        h.el.setAttribute("aria-valuetext", `${Math.round(cur)}${s.id === "files" ? "%" : " пикс."}`);
      }
    };

    const refresh = () => {
      if (!rafId) {
        rafId = window.requestAnimationFrame(() => {
          rafId = 0;
          update();
        });
      }
    };

    const commit = (s: GripSpec, value: number) => {
      const [lo, hi] = s.bounds();
      sizes[s.id] = round1(clampLayoutSize(value, lo, hi));
      sizesRef.current = sizes;
      apply();
      if (s.anchor) s.anchor();
      const panes = getPanes();
      if (drag?.followBottom && panes.scroller) {
        panes.scroller.scrollTo({ top: panes.scroller.scrollHeight, behavior: "instant" as ScrollBehavior });
      }
      refresh();
    };

    const resetOne = (h: HandleRecord) => {
      const s = h.spec();
      delete sizes[s.id];
      sizesRef.current = sizes;
      apply();
      saveLayoutSizes(sizes);
      refresh();
    };

    const finishDrag = (cancel: boolean) => {
      if (!drag) return;
      const { handle, spec, pointerId, startValue, had, moved } = drag;
      drag = null;
      delete handle.el.dataset.grabbing;
      delete document.documentElement.dataset.resizing;
      if (spec.dialog) delete spec.dialog.dataset.layoutResizing;
      if (handle.el.hasPointerCapture?.(pointerId)) {
        try {
          handle.el.releasePointerCapture(pointerId);
        } catch {}
      }
      if (cancel && moved) {
        if (had && startValue !== undefined) sizes[spec.id] = startValue;
        else delete sizes[spec.id];
        sizesRef.current = sizes;
        apply();
      }
      if (moved && !cancel) {
        saveLayoutSizes(sizes);
      }
      refresh();
    };

    const addGrip = (
      parent: Element | null,
      css: string,
      axis: "x" | "y",
      label: string,
      controls: string | null,
      spec: () => GripSpec,
    ) => {
      if (!parent) return;
      // Remove any stale grip of same class first
      parent.querySelectorAll(`:scope > .layout-grip.grip-${css}`).forEach((el) => el.remove());

      const el = document.createElement("div");
      el.className = `layout-grip grip-${css}`;
      el.dataset.axis = axis;
      el.tabIndex = 0;
      el.setAttribute("role", "separator");
      el.setAttribute("aria-orientation", axis === "x" ? "vertical" : "horizontal");
      el.setAttribute("aria-label", label);
      if (controls) el.setAttribute("aria-controls", controls);
      el.title = `${label} · Двойной щелчок: сбросить`;
      parent.append(el);

      const onPointerDown = (e: PointerEvent) => {
        if (drag || !e.isPrimary || e.button !== 0) return;
        e.preventDefault();
        e.stopPropagation();
        const s = spec();
        if (s.dialog) s.dialog.dataset.layoutResizing = "true";
        const panes = getPanes();
        const scroller = panes.scroller;
        const coord = axis === "x" ? e.clientX : e.clientY;
        drag = {
          handle: rec,
          spec: s,
          pointerId: e.pointerId,
          coord,
          start: s.read(),
          startValue: sizes[s.id],
          had: s.id in sizes,
          moved: false,
          followBottom:
            !s.dialog &&
            Boolean(scroller && scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop < 7),
        };
        try {
          el.setPointerCapture(e.pointerId);
        } catch {}
      };

      const onPointerMove = (e: PointerEvent) => {
        if (!drag || drag.pointerId !== e.pointerId || drag.handle !== rec) return;
        const delta = (axis === "x" ? e.clientX : e.clientY) - drag.coord;
        if (!drag.moved && Math.abs(delta) < 2) return;
        if (!drag.moved) {
          drag.moved = true;
          el.dataset.grabbing = "true";
          document.documentElement.dataset.resizing = "";
          document.documentElement.style.setProperty("--drag-cursor", axis === "x" ? "col-resize" : "row-resize");
        }
        commit(drag.spec, drag.start + delta * drag.spec.factor);
      };

      const onPointerUp = (e: PointerEvent) => {
        if (drag?.pointerId === e.pointerId && drag.handle === rec) {
          onPointerMove(e);
          finishDrag(false);
        }
      };

      const onPointerCancel = (e: PointerEvent) => {
        if (drag?.pointerId === e.pointerId && drag.handle === rec) finishDrag(true);
      };

      const onDblClick = (e: MouseEvent) => {
        e.preventDefault();
        resetOne(rec);
      };

      const onKeyDown = (e: KeyboardEvent) => {
        const s = spec();
        const keys = axis === "x" ? ["ArrowLeft", "ArrowRight"] : ["ArrowUp", "ArrowDown"];
        if (![...keys, "Home", "End", "Enter"].includes(e.key)) return;
        e.preventDefault();
        e.stopPropagation();
        if (e.key === "Home" || e.key === "Enter") {
          resetOne(rec);
          return;
        }
        const step = s.id === "files" ? (e.shiftKey ? 9 : 3) : e.shiftKey ? 32 : 8;
        const nextVal =
          e.key === "End"
            ? s.bounds()[1]
            : s.read() + step * (e.key === keys[0] ? -1 : 1) * Math.sign(s.factor);
        commit(s, nextVal);
        saveLayoutSizes(sizes);
      };

      el.addEventListener("pointerdown", onPointerDown);
      el.addEventListener("pointermove", onPointerMove);
      el.addEventListener("pointerup", onPointerUp);
      el.addEventListener("pointercancel", onPointerCancel);
      el.addEventListener("lostpointercapture", onPointerCancel);
      el.addEventListener("dblclick", onDblClick);
      el.addEventListener("keydown", onKeyDown);

      const rec: HandleRecord = {
        el,
        spec,
        cleanup: () => {
          el.removeEventListener("pointerdown", onPointerDown);
          el.removeEventListener("pointermove", onPointerMove);
          el.removeEventListener("pointerup", onPointerUp);
          el.removeEventListener("pointercancel", onPointerCancel);
          el.removeEventListener("lostpointercapture", onPointerCancel);
          el.removeEventListener("dblclick", onDblClick);
          el.removeEventListener("keydown", onKeyDown);
          el.remove();
        },
      };
      handles.push(rec);
    };

    const panes = getPanes();
    const limits = (lo: number, hi: number): [number, number] => [Math.min(lo, hi), hi];

    // 1. Shell splitters
    addGrip(panes.rail, "rail", "x", "Ширина панели инструментов", null, () => ({
      id: "rail",
      read: () => panes.rail?.clientWidth || 52,
      factor: 1,
      bounds: () => [48, 86],
    }));

    addGrip(panes.nav, "nav", "x", "Ширина списка чатов", "sidebar", () => ({
      id: mobileMq.matches ? "nav-mobile" : "nav",
      read: () => panes.nav?.offsetWidth || 238,
      factor: 1,
      bounds: () =>
        mobileMq.matches
          ? limits(222, window.innerWidth - 44)
          : [181, Math.min(420, window.innerWidth * 0.39)],
    }));

    const sideBounds = (isDM: boolean): [number, number] =>
      computeSideBounds({
        isDM,
        viewportWidth: window.innerWidth,
        railWidth: panes.rail?.offsetWidth || 52,
        navWidth: panes.nav?.offsetWidth || 238,
        navClosed: shell.classList.contains("nav-closed"),
      });

    addGrip(panes.stage, "roster", "x", "Ширина списка участников", "team-pane", () => ({
      id: "roster",
      read: () => panes.roster?.offsetWidth || 230,
      factor: -1,
      bounds: () => sideBounds(false),
    }));

    addGrip(panes.stage, "dm", "x", "Ширина панели собеседника", "team-pane", () => ({
      id: "dm",
      read: () => (panes.roster?.offsetWidth || 286) + 16,
      factor: -1,
      bounds: () => sideBounds(true),
    }));

    const draftMax = () =>
      shell.dataset.callInline === "true"
        ? Math.max(45, Math.min(220, window.innerHeight - (panes.call?.offsetHeight || 250) - 176))
        : Math.max(45, Math.min(310, window.innerHeight * 0.36));

    addGrip(panes.composer, "draft", "y", "Высота поля сообщения", "draft", () => ({
      id: "draft",
      read: () => panes.draft?.offsetHeight || 36,
      factor: -1,
      bounds: () => [36, draftMax()],
    }));

    addGrip(panes.stage, "call", "y", "Высота звонка", "call-inline", () => ({
      id: "call",
      read: () => panes.call?.offsetHeight || 250,
      factor: 1,
      bounds: () => {
        const minH = Math.min(205, window.innerHeight * 0.53);
        const draftBudget = parseFloat(shell.style.getPropertyValue("--draft-budget")) || 0;
        return [minH, Math.max(minH, Math.min(window.innerHeight * 0.65, window.innerHeight - 166 - draftBudget))];
      },
    }));

    // 2. Attach dynamic grips to open/mounted Studio dialogs + internal Files/Settings splitters
    const attachDialogsAndSplitters = () => {
      const filesSplit = document.querySelector<HTMLElement>("#files-dialog .files-split");
      if (filesSplit && !attachedSplitters.has(filesSplit)) {
        attachedSplitters.add(filesSplit);
        addGrip(filesSplit, "files", "x", "Ширина списка файлов", "file-list", () => ({
          id: "files",
          read: () => {
            const first = filesSplit.firstElementChild as HTMLElement | null;
            if (!first || !filesSplit.clientWidth) return 46;
            return (first.offsetWidth / filesSplit.clientWidth) * 100;
          },
          factor: filesSplit.clientWidth ? 100 / filesSplit.clientWidth : 0.15,
          bounds: () => [31, 65],
        }));
      }

      const settingsLayout = document.querySelector<HTMLElement>("#settings-dialog .settings-layout");
      if (settingsLayout && !attachedSplitters.has(settingsLayout)) {
        attachedSplitters.add(settingsLayout);
        addGrip(settingsLayout, "settings", "x", "Ширина списка категорий", null, () => ({
          id: "settings",
          read: () => settingsLayout.querySelector<HTMLElement>(".settings-nav")?.offsetWidth || 174,
          factor: 1,
          bounds: () => [135, Math.min(250, (settingsLayout.clientWidth || 680) * 0.44)],
        }));
      }

      for (const d of getDialogs()) {
        if (!d.id || attachedDialogs.has(d)) continue;
        attachedDialogs.add(d);
        d.dataset.layoutWindow = "";
        const isPip = d.id === "demo-call-dialog";
        const edges: Array<"east" | "west" | "bottom" | "top"> = isPip
          ? ["east", "west", "bottom", "top"]
          : ["east", "bottom"];
        for (const edge of edges) {
          const isY = edge === "bottom" || edge === "top";
          const axis = isY ? "y" : "x";
          const label =
            (isY ? "Высота окна" : "Ширина окна") +
            (edge === "west" ? " (левый край)" : edge === "top" ? " (верхний край)" : "");
          addGrip(d, `window-${edge}`, axis, label, null, () => {
            const r = d.getBoundingClientRect();
            const sign = edge === "east" || edge === "bottom" ? 1 : -1;
            const cap = () =>
              isY
                ? Math.min(window.innerHeight - 24, parseFloat(getComputedStyle(d).maxHeight) || window.innerHeight - 26)
                : window.innerWidth - 24;
            const vv = window.visualViewport;
            const minEdge = (isY ? vv?.offsetTop : vv?.offsetLeft) || 0;
            const maxEdge = minEdge + ((isY ? vv?.height : vv?.width) || (isY ? window.innerHeight : window.innerWidth));
            const sizeLimit = isPip
              ? sign > 0
                ? maxEdge - (isY ? r.top : r.left) - 12
                : (isY ? r.bottom : r.right) - minEdge - 12
              : Infinity;
            return {
              dialog: d,
              id: `${d.id}.${isY ? "height" : "width"}`,
              read: () => (isY ? d.offsetHeight : d.offsetWidth),
              bounds: () =>
                limits(
                  isY ? Math.min(190, window.innerHeight * 0.42) : isPip ? 268 : 320,
                  Math.max(Math.min(isY ? r.height : r.width, isY ? 175 : 240), Math.min(cap(), sizeLimit)),
                ),
              factor: sign * (isPip || (isY && d.id === "palette-dialog") ? 1 : 2),
              anchor: isPip
                ? () => {
                    const curW = d.offsetWidth;
                    const curH = d.offsetHeight;
                    const v2 = window.visualViewport;
                    const vx = v2?.offsetLeft ?? 0;
                    const vy = v2?.offsetTop ?? 0;
                    const vw = v2?.width ?? window.innerWidth;
                    const vh = v2?.height ?? window.innerHeight;
                    const left = clampLayoutSize(
                      edge === "west" ? r.right - curW : r.left,
                      vx + 12,
                      Math.max(vx + 12, vx + vw - curW - 12),
                    );
                    const top = clampLayoutSize(
                      edge === "top" ? r.bottom - curH : r.top,
                      vy + 12,
                      Math.max(vy + 12, vy + vh - curH - 12),
                    );
                    d.style.setProperty("--pip-x", `${left}px`);
                    d.style.setProperty("--pip-y", `${top}px`);
                    d.dataset.pipPlaced = "true";
                  }
                : null,
            };
          });
        }
      }
      apply();
      refresh();
    };

    attachDialogsAndSplitters();

    // Watch for newly mounted dialogs / internal splitters when modals open
    const mutObserver = new MutationObserver(() => {
      attachDialogsAndSplitters();
    });
    mutObserver.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["open"] });

    let resizeObserver: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(refresh);
      for (const node of [shell, panes.nav, panes.roster, panes.draft, panes.call]) {
        if (node) resizeObserver.observe(node);
      }
    }

    const onEsc = (e: KeyboardEvent) => {
      if (e.key === "Escape" && drag) {
        e.preventDefault();
        e.stopImmediatePropagation();
        finishDrag(true);
      }
    };
    const onResize = () => {
      if (drag) finishDrag(true);
      refresh();
    };

    document.addEventListener("keydown", onEsc, true);
    window.addEventListener("resize", onResize, { passive: true });

    resetAllFnRef.current = () => {
      sizes = {};
      sizesRef.current = sizes;
      apply();
      saveLayoutSizes(sizes);
      refresh();
    };

    apply();
    refresh();

    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      finishDrag(true);
      mutObserver.disconnect();
      resizeObserver?.disconnect();
      document.removeEventListener("keydown", onEsc, true);
      window.removeEventListener("resize", onResize);
      for (const h of handles) h.cleanup();
    };
  }, [shellRef, depsKey]);

  return { resetAllLayoutSizes, resetNotice };
}
