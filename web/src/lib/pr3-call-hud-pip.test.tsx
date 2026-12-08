import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { TemplateCallSurface } from "@/components/template/TemplateCallSurface";
import { EMPTY_AUDIO_DIAGNOSTICS } from "@/hooks/useCallManager";
import { DEFAULT_CLIENT_SETTINGS } from "@/lib/app-types";

const SELF_MEMBER = {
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
};

const PEER_MEMBER = {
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
};

const BASE_PROPS = {
  callStatus: "connected" as const,
  callTopology: "p2p-mesh" as const,
  activeVoiceChannelId: null,
  voiceChannel: null,
  voiceParticipants: [],
  peerMember: PEER_MEMBER,
  selfMember: SELF_MEMBER,
  members: [SELF_MEMBER, PEER_MEMBER],
  callConnectedAt: Date.now() - 42_000,
  iceState: "connected",
  mediaE2eeActive: true,
  micOn: true,
  deafened: false,
  localSpeaking: false,
  remoteSpeaking: false,
  camOn: false,
  screenOn: false,
  localStream: null,
  screenStream: null,
  remoteStreams: [],
  remoteStreamMeta: {},
  streamAudioPrefs: {},
  streamStats: {
    outFps: 60,
    inFps: 30,
    rttMs: 18,
    outRes: "1920x1080",
    inRes: "1280x720",
    outBitrateMbps: "6.4",
    inBitrateMbps: "2.1",
    outCodec: "VP8",
    inCodec: "AV1",
    encoder: "libvpx",
  },
  packetLossPct: 0.4,
  audioDiagnostics: EMPTY_AUDIO_DIAGNOSTICS,
  inlineDock: true,
  detached: false,
  pipHidden: false,
  onHidePip: vi.fn(),
  onShowPip: vi.fn(),
  onReturnFromHiddenBar: vi.fn(),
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

describe("PR 3 Active call telemetry HUD, settings popover, P2P speaking & hideable PiP", () => {
  it("shows both local and remote P2P speaking indicators in direct audio calls", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface {...BASE_PROPS} localSpeaking={true} remoteSpeaking={true} />,
    );
    expect(html).toContain('class="call-tile is-speaking" id="call-person-tile"');
    expect(html).toContain("Говорит…");
    expect(html).toContain('id="call-p2p-self-indicator"');
    expect(html).toContain('data-speaking="true"');
    expect(html).toContain("Вы · говорите");
  });

  it("renders live telemetry HUD for both broadcaster and viewers when video or screenshare is active", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface {...BASE_PROPS} screenOn={true} />,
    );
    expect(html).toContain('data-testid="call-telemetry-hud"');
    expect(html).toContain("18 мс");
    expect(html).toContain("0.4%");
    expect(html).toContain("6.4 Мбит/с");
    expect(html).toContain("2.1 Мбит/с");
    expect(html).toContain("↑60 / ↓30");
    expect(html).toContain("↑1920x1080 · ↓1280x720");
    expect(html).toContain("VP8/AV1");
  });

  it("renders inline in-call settings popover with devices and quality controls", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        {...BASE_PROPS}
        showStreamSettings={true}
        setShowStreamSettings={vi.fn()}
        clientSettings={DEFAULT_CLIENT_SETTINGS}
        onUpdateClientSettings={vi.fn()}
        callInputDevices={[
          { deviceId: "mic-1", groupId: "g1", kind: "audioinput", label: "Studio Mic", toJSON: () => ({}) },
          { deviceId: "cam-1", groupId: "g2", kind: "videoinput", label: "HD Webcam", toJSON: () => ({}) },
          { deviceId: "spk-1", groupId: "g3", kind: "audiooutput", label: "Headphones", toJSON: () => ({}) },
        ]}
      />,
    );
    expect(html).toContain('data-testid="call-settings-popover"');
    expect(html).toContain("Studio Mic");
    expect(html).toContain("HD Webcam");
    expect(html).toContain("Headphones");
    expect(html).toContain("Экран: разрешение");
    expect(html).toContain("Битрейт видео");
  });

  it("supports hideable floating PiP collapsed into a persistent top status bar", () => {
    // Floating visible PiP shows Hide button and no collapsed bar
    const visiblePipHtml = renderToStaticMarkup(
      <TemplateCallSurface {...BASE_PROPS} inlineDock={false} pipHidden={false} />,
    );
    expect(visiblePipHtml).toContain('id="call-pip-hide"');
    expect(visiblePipHtml).not.toContain('data-testid="call-hidden-bar"');

    // Hidden PiP collapses into top status bar and hides PiP dialog body
    const hiddenPipHtml = renderToStaticMarkup(
      <TemplateCallSurface
        {...BASE_PROPS}
        inlineDock={false}
        pipHidden={true}
        remoteSpeaking={true}
      />,
    );
    expect(hiddenPipHtml).toContain('data-testid="call-hidden-bar"');
    expect(hiddenPipHtml).toContain('id="call-hidden-bar-jump"');
    expect(hiddenPipHtml).toContain('id="call-hidden-bar-expand"');
    expect(hiddenPipHtml).toContain("Bob");
    expect(hiddenPipHtml).toContain("E2EE v4");
    expect(hiddenPipHtml).toContain("call-hidden-dot is-speaking");
    // Dialog content should not render inside #demo-call-dialog while hidden
    expect(hiddenPipHtml).not.toContain('id="call-pip-hide"');

    // When back inline inside the call's chat, hidden bar is not rendered
    const backInlineHtml = renderToStaticMarkup(
      <TemplateCallSurface {...BASE_PROPS} inlineDock={true} detached={false} pipHidden={true} />,
    );
    expect(backInlineHtml).not.toContain('data-testid="call-hidden-bar"');
  });
});
