import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { TemplateCallSurface } from "@/components/template/TemplateCallSurface";
import { EMPTY_AUDIO_DIAGNOSTICS } from "@/hooks/useCallManager";

const BASE_PROPS = {
  callStatus: "idle" as const,
  callTopology: "p2p-mesh" as const,
  activeVoiceChannelId: null,
  voiceChannel: null,
  voiceParticipants: [],
  peerMember: null,
  selfMember: {
    user_id: "u1",
    username: "alice",
    display_name: "Alice",
    role: "admin",
    online: true,
    status_text: "",
    status_color: "",
    avatar_color: "",
    avatar_url: "",
    bio: "",
    identity_pubkey: "",
    online_device_ids: ["dev-alice"],
  },
  members: [
    {
      user_id: "u2",
      username: "bob",
      display_name: "Bob",
      role: "member",
      online: true,
      status_text: "",
      status_color: "",
      avatar_color: "",
      avatar_url: "",
      bio: "",
      identity_pubkey: "",
      online_device_ids: ["dev-bob"],
    },
  ],
  callConnectedAt: null,
  iceState: "new",
  mediaE2eeActive: false,
  micOn: true,
  deafened: false,
  camOn: false,
  screenOn: false,
  localStream: null,
  screenStream: null,
  remoteStreams: [],
  remoteStreamMeta: {},
  streamAudioPrefs: {},
  streamStats: {
    outFps: 0,
    inFps: 0,
    rttMs: null,
    outRes: "",
    inRes: "",
    outBitrateMbps: "0",
    inBitrateMbps: "0",
    outCodec: "",
    inCodec: "",
    encoder: "",
  },
  packetLossPct: 0,
  audioDiagnostics: EMPTY_AUDIO_DIAGNOSTICS,
  inlineDock: false,
  detached: false,
  onToggleDetached: vi.fn(),
  onReturnToChat: vi.fn(),
  onToggleMic: vi.fn(),
  onToggleDeafen: vi.fn(),
  onToggleCam: vi.fn(),
  onToggleScreen: vi.fn(),
  moduleCallActions: [{id: "soundpad-open", moduleId: "plugin.soundpad", label: "Звуки", title: "Soundpad", icon: "music", onRun: vi.fn()}],
  onOpenStreamSettings: vi.fn(),
  onFinish: vi.fn(),
  onFullscreenStream: vi.fn(),
  p2pSendProgress: null,
  p2pRecvProgress: null,
  onSendP2PFile: vi.fn(),
  onCancelP2P: vi.fn(),
  incomingCall: null,
  onAcceptIncoming: vi.fn(),
  onRejectIncoming: vi.fn(),
};

describe("PR 2 P2P call scenarios & auto-E2EE accept UI", () => {
  it("renders one-click auto-enable E2EE v4 accept button on encrypted incoming calls", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        {...BASE_PROPS}
        callStatus="ringing"
        incomingCall={{
          callId: "c-e2ee",
          fromUserId: "u2",
          fromDeviceId: "dev-bob",
          sdp: "v=0",
          sdpType: "offer",
          video: true,
          mediaE2EE: true,
          mediaE2EEVersion: 4,
          requiresE2EEEnable: true,
        }}
      />,
    );
    expect(html).toContain("Принять (включить E2EE)");
    expect(html).toContain("С видео (E2EE)");
    expect(html).toContain("шифрование включится автоматически");
  });

  it("renders 2nd incoming call switch warning while already in an active P2P call", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        {...BASE_PROPS}
        callStatus="connected"
        incomingCall={{
          callId: "c-second",
          fromUserId: "u2",
          fromDeviceId: "dev-bob",
          sdp: "v=0",
          sdpType: "offer",
          video: false,
          mediaE2EE: false,
          mediaE2EEVersion: 0,
          replacesActiveCall: true,
        }}
      />,
    );
    expect(html).toContain("Второй входящий P2P-звонок");
    expect(html).toContain("вы уже в звонке");
    expect(html).toContain("Отклонение сохранит текущий звонок");
  });

  it("renders one-click reconnect banner after unexpected P2P disconnect", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        {...BASE_PROPS}
        disconnectedCallPeer={{
          userId: "u2",
          video: false,
          mediaE2EE: true,
          reason: "ice_failed",
        }}
        onReconnectCall={vi.fn()}
        onDismissReconnect={vi.fn()}
      />,
    );
    expect(html).toContain('data-testid="p2p-reconnect-banner"');
    expect(html).toContain("Звонок прервался");
    expect(html).toContain("Переподключиться");
    expect(html).toContain("Bob");
  });
});
