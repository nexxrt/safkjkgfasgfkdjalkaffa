"use client";

import React, { useCallback, useEffect, useRef, useState } from "react";
import {
  ArrowRight,
  Circle,
  Diamond,
  Download,
  Hand,
  MousePointer2,
  Pencil,
  Plus,
  Redo2,
  Send,
  Square,
  Trash2,
  Type,
  Undo2,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";

export interface BoardStroke {
  x0: number;
  y0: number;
  x1: number;
  y1: number;
  color: string;
  size: number;
}

export type WbTool = "select" | "pan" | "pen" | "rect" | "diamond" | "ellipse" | "arrow" | "text";

export interface WbElement {
  id: string;
  kind: "pen" | "rect" | "diamond" | "ellipse" | "arrow" | "text";
  x: number;
  y: number;
  w: number;
  h: number;
  points?: { x: number; y: number }[];
  stroke: string;
  fill: string;
  strokeWidth: number;
  text?: string;
}

const STROKE_COLORS = ["#f4f4f5", "#ef4444", "#22c55e", "#3b82f6", "#eab308", "#ec4899", "#a855f7", "#06b6d4"];
const FILL_COLORS = ["transparent", "#27272a", "#1e3a5f", "#14532d", "#4c1d95", "#7f1d1d", "#713f12", "#3b0764"];

function genId() {
  return "wb_" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
}

function hitTest(el: WbElement, px: number, py: number): boolean {
  if (el.kind === "pen" && el.points && el.points.length > 0) {
    for (const pt of el.points) {
      if (Math.hypot(pt.x - px, pt.y - py) <= Math.max(12, el.strokeWidth + 6)) return true;
    }
    return false;
  }
  if (el.kind === "arrow") {
    const x1 = el.x;
    const y1 = el.y;
    const x2 = el.x + el.w;
    const y2 = el.y + el.h;
    const dx = x2 - x1;
    const dy = y2 - y1;
    const lenSq = dx * dx + dy * dy || 1;
    const t = Math.max(0, Math.min(1, ((px - x1) * dx + (py - y1) * dy) / lenSq));
    const projX = x1 + t * dx;
    const projY = y1 + t * dy;
    return Math.hypot(px - projX, py - projY) <= 12;
  }
  const minX = Math.min(el.x, el.x + el.w);
  const maxX = Math.max(el.x, el.x + el.w);
  const minY = Math.min(el.y, el.y + el.h);
  const maxY = Math.max(el.y, el.y + el.h);
  return px >= minX - 6 && px <= maxX + 6 && py >= minY - 6 && py <= maxY + 6;
}

export function WhiteboardModal({
  isOpen,
  token,
  wsConnected = true,
  remoteEvent,
  remoteCursors,
  onUpsertElement,
  onDeleteElement,
  onClearBoard,
  onCursorMove,
  onSendImageToChat,
  onClose,
}: {
  isOpen: boolean;
  token: string;
  wsConnected?: boolean;
  remoteEvent?: { seq: number; type: "upsert" | "delete" | "clear"; boardId?: string; element?: WbElement; id?: string } | null;
  remoteCursors?: Record<string, { name: string; color: string; boardId: string; x: number; y: number; ts: number }>;
  incomingStroke?: BoardStroke | null;
  clearSignal?: number;
  onDraw?: (stroke: BoardStroke) => void;
  onClear?: () => void;
  onUpsertElement: (el: WbElement, boardId?: string) => void;
  onDeleteElement: (id: string, boardId?: string) => void;
  onClearBoard: (boardId?: string) => void;
  onCursorMove?: (x: number, y: number, boardId: string) => void;
  onSendImageToChat?: (file: File) => Promise<void>;
  onClose: () => void;
}) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [boardId, setBoardId] = useState("default");
  const [boards, setBoards] = useState<string[]>(["default"]);
  const [elements, setElements] = useState<WbElement[]>([]);
  const [tool, setTool] = useState<WbTool>("rect");
  const [spacePanning, setSpacePanning] = useState(false);
  const [strokeColor, setStrokeColor] = useState("#3b82f6");
  const [fillColor, setFillColor] = useState("#1e3a5f");
  const [strokeWidth, setStrokeWidth] = useState(3);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [editingTextId, setEditingTextId] = useState<string | null>(null);
  const [editingTextVal, setEditingTextVal] = useState("");
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [undoStack, setUndoStack] = useState<WbElement[][]>([]);
  const [redoStack, setRedoStack] = useState<WbElement[][]>([]);
  const [sendingToChat, setSendingToChat] = useState(false);
  const lastCursorSentRef = useRef(0);

  const draftRef = useRef<WbElement | null>(null);
  const dragStateRef = useRef<{
    mode: "draw" | "move" | "pan" | null;
    startX: number;
    startY: number;
    origPan?: { x: number; y: number };
    origEl?: WbElement;
  }>({ mode: null, startX: 0, startY: 0 });

  // Load persisted whiteboard elements when modal opens, board switches, or WS reconnects
  useEffect(() => {
    if (!isOpen || !token || !wsConnected) return;
    let alive = true;
    fetch(`/api/whiteboard?board_id=${encodeURIComponent(boardId)}`, { headers: { Authorization: `Bearer ${token}` } })
      .then((r) => (r.ok ? r.json() : null))
      .then((d) => {
        if (!alive || !d) return;
        if (Array.isArray(d.boards) && d.boards.length > 0) {
          setBoards((prev) => Array.from(new Set([...d.boards, ...prev, boardId])));
        }
        if (!d.elements) return;
        const loaded: WbElement[] = [];
        for (const row of d.elements as { id: string; data_json: string }[]) {
          try {
            const parsed = JSON.parse(row.data_json) as WbElement;
            if (parsed && parsed.id) loaded.push(parsed);
          } catch {}
        }
        setElements(loaded);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [isOpen, token, boardId, wsConnected]);

  // Apply remote WS events for the active board
  useEffect(() => {
    if (!remoteEvent) return;
    const evBoard = remoteEvent.boardId || "default";
    if (evBoard && !boards.includes(evBoard)) {
      setBoards((prev) => (prev.includes(evBoard) ? prev : [...prev, evBoard]));
    }
    if (evBoard !== boardId) return;
    if (remoteEvent.type === "clear") {
      setElements([]);
      setSelectedId(null);
    } else if (remoteEvent.type === "delete" && remoteEvent.id) {
      setElements((prev) => prev.filter((e) => e.id !== remoteEvent.id));
      if (selectedId === remoteEvent.id) setSelectedId(null);
    } else if (remoteEvent.type === "upsert" && remoteEvent.element) {
      const el = remoteEvent.element;
      setElements((prev) => {
        const idx = prev.findIndex((e) => e.id === el.id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = el;
          return next;
        }
        return [...prev, el];
      });
    }
  }, [remoteEvent]); // eslint-disable-line react-hooks/exhaustive-deps

  const drawCanvas = useCallback(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    const targetW = Math.max(1, Math.floor(rect.width * dpr));
    const targetH = Math.max(1, Math.floor(rect.height * dpr));
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW;
      canvas.height = targetH;
    }

    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.fillStyle = "#18191c";
    ctx.fillRect(0, 0, rect.width, rect.height);

    // Subtle dot grid
    const gridGap = 24 * zoom;
    const offX = ((pan.x % gridGap) + gridGap) % gridGap;
    const offY = ((pan.y % gridGap) + gridGap) % gridGap;
    ctx.fillStyle = "rgba(255,255,255,0.07)";
    for (let x = offX; x < rect.width; x += gridGap) {
      for (let y = offY; y < rect.height; y += gridGap) {
        ctx.fillRect(x, y, 1.5, 1.5);
      }
    }

    ctx.translate(pan.x, pan.y);
    ctx.scale(zoom, zoom);

    const all = draftRef.current ? [...elements, draftRef.current] : elements;
    for (const el of all) {
      ctx.save();
      ctx.strokeStyle = el.stroke;
      ctx.fillStyle = el.fill || "transparent";
      ctx.lineWidth = el.strokeWidth;
      ctx.lineCap = "round";
      ctx.lineJoin = "round";

      const x = Math.min(el.x, el.x + el.w);
      const y = Math.min(el.y, el.y + el.h);
      const w = Math.abs(el.w);
      const h = Math.abs(el.h);

      if (el.kind === "pen" && el.points && el.points.length > 1) {
        ctx.beginPath();
        ctx.moveTo(el.points[0].x, el.points[0].y);
        for (let i = 1; i < el.points.length; i++) {
          ctx.lineTo(el.points[i].x, el.points[i].y);
        }
        ctx.stroke();
      } else if (el.kind === "rect") {
        ctx.beginPath();
        ctx.roundRect(x, y, Math.max(4, w), Math.max(4, h), 8);
        if (el.fill && el.fill !== "transparent") ctx.fill();
        ctx.stroke();
      } else if (el.kind === "diamond") {
        const cx = x + w / 2;
        const cy = y + h / 2;
        ctx.beginPath();
        ctx.moveTo(cx, y);
        ctx.lineTo(x + w, cy);
        ctx.lineTo(cx, y + h);
        ctx.lineTo(x, cy);
        ctx.closePath();
        if (el.fill && el.fill !== "transparent") ctx.fill();
        ctx.stroke();
      } else if (el.kind === "ellipse") {
        ctx.beginPath();
        ctx.ellipse(x + w / 2, y + h / 2, Math.max(2, w / 2), Math.max(2, h / 2), 0, 0, Math.PI * 2);
        if (el.fill && el.fill !== "transparent") ctx.fill();
        ctx.stroke();
      } else if (el.kind === "arrow") {
        const x1 = el.x;
        const y1 = el.y;
        const x2 = el.x + el.w;
        const y2 = el.y + el.h;
        ctx.beginPath();
        ctx.moveTo(x1, y1);
        ctx.lineTo(x2, y2);
        ctx.stroke();
        const angle = Math.atan2(y2 - y1, x2 - x1);
        const head = 12 + el.strokeWidth;
        ctx.beginPath();
        ctx.moveTo(x2, y2);
        ctx.lineTo(x2 - head * Math.cos(angle - Math.PI / 6), y2 - head * Math.sin(angle - Math.PI / 6));
        ctx.moveTo(x2, y2);
        ctx.lineTo(x2 - head * Math.cos(angle + Math.PI / 6), y2 - head * Math.sin(angle + Math.PI / 6));
        ctx.stroke();
      } else if (el.kind === "text") {
        ctx.beginPath();
        ctx.roundRect(x, y, Math.max(110, w), Math.max(44, h), 8);
        ctx.fillStyle = el.fill && el.fill !== "transparent" ? el.fill : "#27272a";
        ctx.fill();
        ctx.stroke();
      }

      if (el.text) {
        ctx.fillStyle = "#f4f4f5";
        ctx.font = "500 14px Inter, system-ui, sans-serif";
        ctx.textAlign = "center";
        ctx.textBaseline = "middle";
        const lines = el.text.split("\n");
        const boxW = Math.max(el.kind === "text" ? 110 : 40, w);
        const boxH = Math.max(el.kind === "text" ? 44 : 24, h);
        const cx = x + boxW / 2;
        const startY = y + boxH / 2 - ((lines.length - 1) * 18) / 2;
        lines.forEach((line, idx) => {
          ctx.fillText(line, cx, startY + idx * 18, boxW - 14);
        });
      }

      if (el.id === selectedId) {
        ctx.strokeStyle = "#818cf8";
        ctx.lineWidth = 1.5 / zoom;
        ctx.setLineDash([5 / zoom, 4 / zoom]);
        if (el.kind === "arrow") {
          ctx.strokeRect(Math.min(el.x, el.x + el.w) - 6, Math.min(el.y, el.y + el.h) - 6, Math.abs(el.w) + 12, Math.abs(el.h) + 12);
        } else if (el.kind !== "pen") {
          ctx.strokeRect(x - 5, y - 5, Math.max(el.kind === "text" ? 110 : 4, w) + 10, Math.max(el.kind === "text" ? 44 : 4, h) + 10);
        }
      }
      ctx.restore();
    }
    // Render live remote peer cursors
    if (remoteCursors) {
      const now = Date.now();
      for (const cur of Object.values(remoteCursors)) {
        if (cur.boardId !== boardId || now - cur.ts > 8000) continue;
        ctx.save();
        ctx.translate(cur.x, cur.y);
        ctx.fillStyle = cur.color || "#6366f1";
        ctx.beginPath();
        ctx.moveTo(0, 0);
        ctx.lineTo(12 / zoom, 4 / zoom);
        ctx.lineTo(5 / zoom, 12 / zoom);
        ctx.closePath();
        ctx.fill();
        ctx.font = `600 ${11 / zoom}px Inter, system-ui, sans-serif`;
        const padX = 5 / zoom;
        const label = cur.name || "User";
        const tw = ctx.measureText(label).width;
        ctx.fillStyle = cur.color || "#6366f1";
        ctx.beginPath();
        ctx.roundRect(10 / zoom, 10 / zoom, tw + padX * 2, 16 / zoom, 4 / zoom);
        ctx.fill();
        ctx.fillStyle = "#ffffff";
        ctx.textAlign = "left";
        ctx.textBaseline = "middle";
        ctx.fillText(label, 10 / zoom + padX, 18 / zoom);
        ctx.restore();
      }
    }
    ctx.restore();
  }, [elements, pan, zoom, selectedId, remoteCursors, boardId]);

  useEffect(() => {
    if (!isOpen) return;
    drawCanvas();
  }, [isOpen, drawCanvas]);

  // Full Miro/Excalidraw keyboard shortcuts
  useEffect(() => {
    if (!isOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (editingTextId) return;
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA") return;
      const k = e.key.toLowerCase();
      if (e.code === "Space" && !e.repeat) {
        e.preventDefault();
        setSpacePanning(true);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && k === "z") {
        e.preventDefault();
        if (e.shiftKey) handleRedo();
        else handleUndo();
        return;
      }
      if ((e.ctrlKey || e.metaKey) && k === "y") {
        e.preventDefault();
        handleRedo();
        return;
      }
      if ((e.ctrlKey || e.metaKey) && k === "d" && selectedId) {
        e.preventDefault();
        const orig = elements.find((x) => x.id === selectedId);
        if (orig) {
          const dup: WbElement = {
            ...orig,
            id: genId(),
            x: orig.x + 24,
            y: orig.y + 24,
            points: orig.points ? orig.points.map((p) => ({ x: p.x + 24, y: p.y + 24 })) : undefined,
          };
          setUndoStack((s) => [...s.slice(-20), elements]);
          setRedoStack([]);
          setElements((prev) => [...prev, dup]);
          setSelectedId(dup.id);
          onUpsertElement(dup, boardId);
        }
        return;
      }
      if ((e.key === "Delete" || e.key === "Backspace") && selectedId) {
        e.preventDefault();
        setUndoStack((s) => [...s.slice(-20), elements]);
        setRedoStack([]);
        setElements((prev) => prev.filter((x) => x.id !== selectedId));
        onDeleteElement(selectedId, boardId);
        setSelectedId(null);
      } else if (e.key === "Escape") {
        setSelectedId(null);
      } else if (!e.ctrlKey && !e.metaKey && !e.altKey) {
        if (k === "v" || k === "1") setTool("select");
        else if (k === "h") setTool("pan");
        else if (k === "r" || k === "2") setTool("rect");
        else if (k === "d" || k === "3") setTool("diamond");
        else if (k === "o" || k === "4") setTool("ellipse");
        else if (k === "a" || k === "5") setTool("arrow");
        else if (k === "t" || k === "6") setTool("text");
        else if (k === "p" || k === "7") setTool("pen");
        else if (k === "=" || k === "+") setZoom((z) => Math.min(2.5, +(z + 0.15).toFixed(2)));
        else if (k === "-") setZoom((z) => Math.max(0.4, +(z - 0.15).toFixed(2)));
        else if (k === "0") { setZoom(1); setPan({ x: 0, y: 0 }); }
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === "Space") setSpacePanning(false);
    };
    window.addEventListener("keydown", onKey);
    window.addEventListener("keyup", onKeyUp);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("keyup", onKeyUp);
    };
  }, [isOpen, selectedId, editingTextId, elements, boardId, onDeleteElement, onUpsertElement]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!isOpen) return null;

  const toWorld = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    return {
      x: (e.clientX - rect.left - pan.x) / zoom,
      y: (e.clientY - rect.top - pan.y) / zoom,
      sx: e.clientX - rect.left,
      sy: e.clientY - rect.top,
    };
  };

  const handlePointerDown = (e: React.PointerEvent<HTMLCanvasElement>) => {
    if (editingTextId) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    const pt = toWorld(e);

    if (tool === "pan" || spacePanning || e.button === 1) {
      dragStateRef.current = { mode: "pan", startX: pt.sx, startY: pt.sy, origPan: { ...pan } };
      return;
    }

    if (tool === "select") {
      const hit = [...elements].reverse().find((el) => hitTest(el, pt.x, pt.y));
      if (hit) {
        setSelectedId(hit.id);
        dragStateRef.current = { mode: "move", startX: pt.x, startY: pt.y, origEl: { ...hit, points: hit.points ? [...hit.points] : undefined } };
      } else {
        setSelectedId(null);
        dragStateRef.current = { mode: "pan", startX: pt.sx, startY: pt.sy, origPan: { ...pan } };
      }
      return;
    }

    if (tool === "text") {
      const newEl: WbElement = {
        id: genId(),
        kind: "text",
        x: pt.x - 65,
        y: pt.y - 24,
        w: 140,
        h: 52,
        stroke: strokeColor,
        fill: fillColor === "transparent" ? "#27272a" : fillColor,
        strokeWidth: 2,
        text: "Заметка",
      };
      setUndoStack((s) => [...s.slice(-20), elements]);
      setRedoStack([]);
      setElements((prev) => [...prev, newEl]);
      onUpsertElement(newEl, boardId);
      setSelectedId(newEl.id);
      setEditingTextId(newEl.id);
      setEditingTextVal("Заметка");
      setTool("select");
      return;
    }

    const id = genId();
    const draft: WbElement = {
      id,
      kind: tool,
      x: pt.x,
      y: pt.y,
      w: 0,
      h: 0,
      points: tool === "pen" ? [{ x: pt.x, y: pt.y }] : undefined,
      stroke: strokeColor,
      fill: fillColor,
      strokeWidth,
    };
    draftRef.current = draft;
    dragStateRef.current = { mode: "draw", startX: pt.x, startY: pt.y };
    drawCanvas();
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const pt = toWorld(e);
    if (onCursorMove) {
      const now = Date.now();
      if (now - lastCursorSentRef.current > 220) {
        lastCursorSentRef.current = now;
        onCursorMove(pt.x, pt.y, boardId);
      }
    }
    const st = dragStateRef.current;
    if (!st.mode) return;

    if (st.mode === "pan" && st.origPan) {
      setPan({ x: st.origPan.x + (pt.sx - st.startX), y: st.origPan.y + (pt.sy - st.startY) });
      return;
    }

    if (st.mode === "move" && st.origEl) {
      const dx = pt.x - st.startX;
      const dy = pt.y - st.startY;
      const moved: WbElement = {
        ...st.origEl,
        x: st.origEl.x + dx,
        y: st.origEl.y + dy,
        points: st.origEl.points?.map((p) => ({ x: p.x + dx, y: p.y + dy })),
      };
      setElements((prev) => prev.map((el) => (el.id === moved.id ? moved : el)));
      return;
    }

    if (st.mode === "draw" && draftRef.current) {
      if (draftRef.current.kind === "pen" && draftRef.current.points) {
        draftRef.current.points.push({ x: pt.x, y: pt.y });
      } else {
        draftRef.current.w = pt.x - st.startX;
        draftRef.current.h = pt.y - st.startY;
      }
      drawCanvas();
    }
  };

  const handlePointerUp = () => {
    const st = dragStateRef.current;
    dragStateRef.current = { mode: null, startX: 0, startY: 0 };

    if (st.mode === "move" && st.origEl) {
      const latest = elements.find((e) => e.id === st.origEl!.id);
      if (latest) onUpsertElement(latest, boardId);
      return;
    }

    if (st.mode === "draw" && draftRef.current) {
      const finished = draftRef.current;
      draftRef.current = null;
      const isTiny =
        finished.kind === "pen"
          ? (finished.points?.length || 0) < 2
          : Math.abs(finished.w) < 6 && Math.abs(finished.h) < 6;
      if (!isTiny) {
        setUndoStack((s) => [...s.slice(-20), elements]);
        setRedoStack([]);
        setElements((prev) => [...prev, finished]);
        onUpsertElement(finished, boardId);
        setSelectedId(finished.id);
      }
      drawCanvas();
    }
  };

  const handleDoubleClick = (e: React.MouseEvent<HTMLCanvasElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const wx = (e.clientX - rect.left - pan.x) / zoom;
    const wy = (e.clientY - rect.top - pan.y) / zoom;
    const hit = [...elements].reverse().find((el) => el.kind !== "pen" && hitTest(el, wx, wy));
    if (hit) {
      setSelectedId(hit.id);
      setEditingTextId(hit.id);
      setEditingTextVal(hit.text || "");
    }
  };

  const commitTextEdit = () => {
    if (!editingTextId) return;
    const target = elements.find((e) => e.id === editingTextId);
    if (target) {
      const updated = { ...target, text: editingTextVal };
      setElements((prev) => prev.map((e) => (e.id === editingTextId ? updated : e)));
      onUpsertElement(updated, boardId);
    }
    setEditingTextId(null);
  };

  const handleUndo = () => {
    if (undoStack.length === 0) return;
    const prev = undoStack[undoStack.length - 1];
    setRedoStack((r) => [...r, elements]);
    setUndoStack((u) => u.slice(0, -1));
    setElements(prev);
    for (const el of prev) onUpsertElement(el, boardId);
    const prevIds = new Set(prev.map((e) => e.id));
    for (const el of elements) {
      if (!prevIds.has(el.id)) onDeleteElement(el.id, boardId);
    }
  };

  const handleRedo = () => {
    if (redoStack.length === 0) return;
    const next = redoStack[redoStack.length - 1];
    setUndoStack((u) => [...u, elements]);
    setRedoStack((r) => r.slice(0, -1));
    setElements(next);
    for (const el of next) onUpsertElement(el, boardId);
  };

  const exportPng = async (sendToChat: boolean) => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const prevSel = selectedId;
    setSelectedId(null);
    await new Promise((r) => setTimeout(r, 30));
    canvas.toBlob(async (blob) => {
      setSelectedId(prevSel);
      if (!blob) return;
      if (sendToChat && onSendImageToChat) {
        setSendingToChat(true);
        try {
          const file = new File([blob], `whiteboard-${Date.now()}.png`, { type: "image/png" });
          await onSendImageToChat(file);
        } finally {
          setSendingToChat(false);
        }
      } else {
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = `hypercord-board-${Date.now()}.png`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 10_000);
      }
    }, "image/png");
  };

  const TOOLS: { id: WbTool; icon: React.ReactNode; label: string }[] = [
    { id: "select", icon: <MousePointer2 className="h-4 w-4" />, label: "Выбор / перемещение" },
    { id: "pan", icon: <Hand className="h-4 w-4" />, label: "Перемещение холста" },
    { id: "rect", icon: <Square className="h-4 w-4" />, label: "Блок (прямоугольник)" },
    { id: "diamond", icon: <Diamond className="h-4 w-4" />, label: "Условие (ромб)" },
    { id: "ellipse", icon: <Circle className="h-4 w-4" />, label: "Эллипс" },
    { id: "arrow", icon: <ArrowRight className="h-4 w-4" />, label: "Стрелка / связь" },
    { id: "text", icon: <Type className="h-4 w-4" />, label: "Текст / стикер" },
    { id: "pen", icon: <Pencil className="h-4 w-4" />, label: "Карандаш" },
  ];

  return (
    <div
      data-testid="whiteboard-modal"
      data-theme="graphite"
      role="dialog"
      aria-modal="true"
      aria-label="Доска (Whiteboard)"
      className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center p-2 sm:p-4"
      style={{ background: "#07070875", backdropFilter: "blur(2px)" }}
      onClick={onClose}
    >
      <div
        className="animate-modal-in flex h-[92vh] w-full max-w-6xl flex-col overflow-hidden rounded-[14px] border border-white/10 bg-[#202021]/95 shadow-2xl"
        style={{ backdropFilter: "blur(21px) saturate(115%)" }}
        onClick={(e) => e.stopPropagation()}
      >
        {/* Board Tabs Bar */}
        <div className="flex items-center gap-1 overflow-x-auto border-b border-white/10 bg-[#18181a] px-3 py-1.5 text-xs">
          {boards.map((b) => (
            <button
              key={b}
              onClick={() => {
                setBoardId(b);
                setSelectedId(null);
                setUndoStack([]);
                setRedoStack([]);
              }}
              className={`shrink-0 rounded-md px-2.5 py-1 font-medium transition ${
                boardId === b ? "bg-indigo-600 text-white" : "bg-zinc-800/80 text-zinc-400 hover:bg-zinc-700 hover:text-zinc-200"
              }`}
            >
              {b === "default" ? "Основная" : b}
            </button>
          ))}
          <button
            onClick={() => {
              const name = prompt("Название новой доски:")?.trim();
              if (!name) return;
              const clean = name.slice(0, 40);
              setBoards((prev) => (prev.includes(clean) ? prev : [...prev, clean]));
              setBoardId(clean);
              setElements([]);
              setSelectedId(null);
            }}
            title="Создать новую вкладку доски"
            className="flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
          >
            <Plus className="h-3.5 w-3.5" /> Доска
          </button>
          <span className="ml-auto hidden md:inline text-[10px] text-zinc-500">
            Клавиши: V выбор • R блок • D ромб • O эллипс • A стрелка • T текст • P перо • Space рука • Ctrl+Z/D • Del
          </span>
        </div>

        {/* Top Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 bg-[#232428] px-3 py-2">
          <div className="flex items-center gap-2">
            <span className="text-sm font-bold text-white">🎨 Доска схем</span>
            <span className="hidden sm:inline text-[11px] text-emerald-400">
              ● Автосохранение
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-1">
            {TOOLS.map((t) => (
              <button
                key={t.id}
                onClick={() => setTool(t.id)}
                title={t.label}
                className={`rounded-lg p-1.5 transition active:scale-95 ${
                  tool === t.id ? "bg-indigo-600 text-white" : "text-zinc-300 hover:bg-zinc-700"
                }`}
              >
                {t.icon}
              </button>
            ))}
            <div className="mx-1 h-5 w-px bg-zinc-700" />
            <button onClick={handleUndo} disabled={undoStack.length === 0} title="Отменить" className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700 disabled:opacity-30">
              <Undo2 className="h-4 w-4" />
            </button>
            <button onClick={handleRedo} disabled={redoStack.length === 0} title="Повторить" className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700 disabled:opacity-30">
              <Redo2 className="h-4 w-4" />
            </button>
            <button onClick={() => setZoom((z) => Math.max(0.4, +(z - 0.15).toFixed(2)))} title="Уменьшить" className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700">
              <ZoomOut className="h-4 w-4" />
            </button>
            <span className="w-10 text-center text-[11px] text-zinc-300">{Math.round(zoom * 100)}%</span>
            <button onClick={() => setZoom((z) => Math.min(2.5, +(z + 0.15).toFixed(2)))} title="Увеличить" className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700">
              <ZoomIn className="h-4 w-4" />
            </button>
            <div className="mx-1 h-5 w-px bg-zinc-700" />
            <button onClick={() => exportPng(false)} title="Скачать PNG" className="flex items-center gap-1 rounded-lg bg-zinc-700 px-2 py-1 text-xs text-zinc-100 hover:bg-zinc-600">
              <Download className="h-3.5 w-3.5" /> PNG
            </button>
            {onSendImageToChat && (
              <button
                onClick={() => exportPng(true)}
                disabled={sendingToChat}
                title="Отправить снимок доски в чат"
                className="flex items-center gap-1 rounded-lg bg-indigo-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                <Send className="h-3.5 w-3.5" /> {sendingToChat ? "..." : "В чат"}
              </button>
            )}
            <button
              data-testid="board-clear-btn"
              onClick={() => {
                setUndoStack((s) => [...s.slice(-20), elements]);
                setElements([]);
                setSelectedId(null);
                onClearBoard(boardId);
              }}
              className="flex items-center gap-1 rounded-lg bg-rose-600/90 px-2 py-1 text-xs font-semibold text-white hover:bg-rose-500"
            >
              <Trash2 className="h-3.5 w-3.5" /> Очистить
            </button>
            <button onClick={onClose} className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white">
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Style Bar */}
        <div className="flex flex-wrap items-center gap-3 border-b border-zinc-800 bg-[#2b2d31] px-3 py-1.5 text-xs">
          <div className="flex items-center gap-1">
            <span className="text-zinc-400">Контур:</span>
            {STROKE_COLORS.map((c) => (
              <button
                key={c}
                onClick={() => {
                  setStrokeColor(c);
                  if (selectedId) {
                    const target = elements.find((e) => e.id === selectedId);
                    if (target) {
                      const upd = { ...target, stroke: c };
                      setElements((p) => p.map((x) => (x.id === selectedId ? upd : x)));
                      onUpsertElement(upd, boardId);
                    }
                  }
                }}
                style={{ backgroundColor: c }}
                className={`h-4 w-4 rounded-full border border-zinc-600 ${strokeColor === c ? "ring-2 ring-indigo-400 scale-110" : ""}`}
              />
            ))}
          </div>
          <div className="flex items-center gap-1">
            <span className="text-zinc-400">Заливка:</span>
            {FILL_COLORS.map((c) => (
              <button
                key={c}
                onClick={() => {
                  setFillColor(c);
                  if (selectedId) {
                    const target = elements.find((e) => e.id === selectedId);
                    if (target) {
                      const upd = { ...target, fill: c };
                      setElements((p) => p.map((x) => (x.id === selectedId ? upd : x)));
                      onUpsertElement(upd, boardId);
                    }
                  }
                }}
                style={{ backgroundColor: c === "transparent" ? "#18191c" : c }}
                title={c === "transparent" ? "Без заливки" : c}
                className={`h-4 w-4 rounded border border-zinc-600 ${fillColor === c ? "ring-2 ring-indigo-400 scale-110" : ""}`}
              />
            ))}
          </div>
          <div className="flex items-center gap-1.5">
            <span className="text-zinc-400">Толщина:</span>
            <input
              type="range"
              min={1}
              max={10}
              value={strokeWidth}
              onChange={(e) => setStrokeWidth(Number(e.target.value))}
              className="w-20 accent-indigo-500"
            />
          </div>
          {selectedId && (
            <button
              onClick={() => {
                setUndoStack((s) => [...s.slice(-20), elements]);
                setElements((prev) => prev.filter((x) => x.id !== selectedId));
                onDeleteElement(selectedId, boardId);
                setSelectedId(null);
              }}
              className="ml-auto rounded bg-rose-600/20 px-2 py-0.5 text-rose-300 hover:bg-rose-600/40"
            >
              Удалить выбранный (Del)
            </button>
          )}
        </div>

        {/* Interactive Canvas */}
        <div className="relative flex-1 overflow-hidden">
          <canvas
            ref={canvasRef}
            data-testid="whiteboard-canvas"
            onPointerDown={handlePointerDown}
            onPointerMove={handlePointerMove}
            onPointerUp={handlePointerUp}
            onPointerCancel={handlePointerUp}
            onDoubleClick={handleDoubleClick}
            onWheel={(e) => {
              e.preventDefault();
              const delta = e.deltaY < 0 ? 0.1 : -0.1;
              setZoom((z) => Math.max(0.4, Math.min(2.5, +(z + delta).toFixed(2))));
            }}
            style={{ touchAction: "none" }}
            className={`h-full w-full ${tool === "pan" ? "cursor-grab active:cursor-grabbing" : tool === "select" ? "cursor-default" : "cursor-crosshair"}`}
          />

          {editingTextId && (
            <div className="animate-menu-in absolute left-1/2 top-4 z-20 flex -translate-x-1/2 items-center gap-2 rounded-xl border border-indigo-500 bg-[#1e1f22] p-2 shadow-2xl">
              <textarea
                rows={2}
                autoFocus
                value={editingTextVal}
                onChange={(e) => setEditingTextVal(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey) {
                    e.preventDefault();
                    commitTextEdit();
                  } else if (e.key === "Escape") {
                    setEditingTextId(null);
                  }
                }}
                placeholder="Текст блока..."
                className="w-60 resize-none rounded bg-[#2b2d31] px-2 py-1 text-xs text-white outline-none"
              />
              <button onClick={commitTextEdit} className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500">
                OK
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
