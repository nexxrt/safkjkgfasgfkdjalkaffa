"use client";

import React from "react";
import type { Member } from "@/lib/chat-types";

const FALLBACK_TONES = [
  "#304664",
  "#2f4d44",
  "#493a64",
  "#5a4134",
  "#384c5e",
  "#4c3a4f",
  "#3f4d36",
];

function hashString(input: string): number {
  let h = 0;
  for (let i = 0; i < input.length; i++) {
    h = (h * 31 + input.charCodeAt(i)) | 0;
  }
  return Math.abs(h);
}

export function memberDisplayName(member?: Partial<Member> | null, fallback = "Пользователь"): string {
  if (!member) return fallback;
  return (member.display_name || member.username || fallback).trim();
}

export function memberInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[1][0]).toUpperCase();
}

export function TemplateAvatar({
  member,
  name,
  className = "member-avatar",
  title,
  speaking = false,
}: {
  member?: Partial<Member> | null;
  name?: string;
  className?: string;
  title?: string;
  speaking?: boolean;
}) {
  const label = name || memberDisplayName(member);
  const bg = member?.avatar_color || FALLBACK_TONES[hashString(label) % FALLBACK_TONES.length];
  const ringStyle: React.CSSProperties | undefined = speaking
    ? { boxShadow: "0 0 0 2px #4cc38a, 0 0 10px rgba(76, 195, 138, 0.45)" }
    : undefined;

  if (member?.avatar_url) {
    return (
      <img
        className={className}
        src={member.avatar_url}
        alt=""
        title={title}
        draggable={false}
        style={ringStyle}
      />
    );
  }

  return (
    <span
      className={className}
      title={title}
      aria-hidden="true"
      style={{
        display: "inline-grid",
        placeItems: "center",
        background: bg,
        color: "#f4f4f6",
        fontWeight: 600,
        fontSize: className.includes("dm-avatar") ? "16px" : className.includes("voice-avatar") ? "9px" : "10px",
        letterSpacing: "-0.02em",
        userSelect: "none",
        ...ringStyle,
      }}
    >
      {memberInitials(label)}
    </span>
  );
}
