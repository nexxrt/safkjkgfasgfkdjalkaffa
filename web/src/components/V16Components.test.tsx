import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { b64uEncode, randomBytes } from "@/lib/crypto";
import { TamagotchiPet, compareSemver, isServerVersionNewer } from "./TamagotchiPet";
import { ServerMonitorModal } from "./ServerMonitorModal";
import { SecurityV2Panel } from "./SecurityV2Panel";
import { OnboardingView } from "./OnboardingView";
import { KanbanBoardModal, sealKanbanFileKey, unsealKanbanFileKey } from "./KanbanBoardModal";
import { CallStage } from "./call/CallStage";
import { ChatComposer } from "./chat/ChatComposer";
import { DEFAULT_CLIENT_SETTINGS } from "@/lib/app-types";

describe("v1.6.0 UI components & Kanban/Tamagotchi/Monitor/SecurityV2 contracts", () => {
  it("SemVer comparison & Tamagotchi hard-hat states (yellow only when server > client, white when up-to-date or client newer, none without server version)", () => {
    expect(compareSemver("1.6.1", "1.6.0")).toBe(1);
    expect(compareSemver("v1.6.0", "1.6.0")).toBe(0);
    expect(compareSemver("1.6.0", "1.6.1")).toBe(-1);
    expect(compareSemver("1.10.0", "1.9.9")).toBe(1);
    expect(isServerVersionNewer("1.6.1", "1.6.0")).toBe(true);
    expect(isServerVersionNewer("1.6.0", "1.6.0")).toBe(false);
    // Regression: newer local/dev client MUST NOT trigger infinite yellow hard-hat update banner!
    expect(isServerVersionNewer("1.6.0", "1.6.1")).toBe(false);

    const yellowHtml = renderToStaticMarkup(
      <TamagotchiPet lastMessageAt={Math.floor(Date.now() / 1000)} clientVersion="1.6.0" serverVersion="1.6.1" />,
    );
    expect(yellowHtml).toContain('data-helmet="yellow"');
    expect(yellowHtml).toContain('data-update-available="true"');
    expect(yellowHtml).toContain('data-testid="tamagotchi-update-badge"');

    const whiteHtml = renderToStaticMarkup(
      <TamagotchiPet lastMessageAt={Math.floor(Date.now() / 1000)} clientVersion="1.6.0" serverVersion="1.6.0" />,
    );
    expect(whiteHtml).toContain('data-helmet="white"');
    expect(whiteHtml).toContain('data-update-available="false"');

    const newerClientHtml = renderToStaticMarkup(
      <TamagotchiPet lastMessageAt={Math.floor(Date.now() / 1000)} clientVersion="1.6.1" serverVersion="1.6.0" />,
    );
    expect(newerClientHtml).toContain('data-helmet="white"');
    expect(newerClientHtml).toContain('data-update-available="false"');

    const noServerVerHtml = renderToStaticMarkup(
      <TamagotchiPet lastMessageAt={Math.floor(Date.now() / 1000)} clientVersion="1.6.0" serverVersion="" />,
    );
    expect(noServerVerHtml).toContain('data-helmet="none"');

    const deadHtml = renderToStaticMarkup(
      <TamagotchiPet lastMessageAt={0} wsConnected={false} pingMs={0} clientVersion="1.6.0" serverVersion="1.6.0" />,
    );
    expect(deadHtml).toContain('data-health="dead"');
  });

  it("ServerMonitorModal renders 3 sparklines, excludes 0ms disconnected samples from avg RTT, and displays SSH metrics", () => {
    const html = renderToStaticMarkup(
      <ServerMonitorModal
        isOpen={true}
        onClose={() => {}}
        wsConnected={true}
        pingMs={60}
        packetLossPct={1.5}
        clientVersion="1.6.0"
        serverMetrics={{
          version: "1.6.1",
          uptime_sec: 3600,
          goroutines: 42,
          num_cpu: 4,
          alloc_mb: 32,
          sys_mb: 64,
          ws_clients: 3,
          db_messages: 120,
          load_high: false,
          ssh_failed_since_boot: 4,
          ssh_failed_total: 99,
          ssh_log_available: true,
        }}
        telemetryHistory={[
          { ts: 1, pingMs: 40, available: 100, packetLossPct: 0.5 },
          { ts: 2, pingMs: 0, available: 0, packetLossPct: 5.0 },
          { ts: 3, pingMs: 60, available: 100, packetLossPct: 1.5 },
        ]}
        formatDuration={(s) => `${s}s`}
      />,
    );

    expect(html).toContain('data-testid="monitor-update-banner"');
    expect(html).toContain('data-testid="chart-ping"');
    expect(html).toContain('data-testid="chart-availability"');
    expect(html).toContain('data-testid="chart-packet-loss"');
    // Connected pings are [40, 60] -> average MUST be 50ms (NOT 33ms with 0ms disconnect!)
    expect(html).toContain("50ms");
    expect(html).toContain('data-testid="monitor-ssh-failed"');
    expect(html).toContain("4 / 99");

    // When client > server, update banner MUST NOT appear
    const noBannerHtml = renderToStaticMarkup(
      <ServerMonitorModal
        isOpen={true}
        onClose={() => {}}
        wsConnected={true}
        pingMs={25}
        packetLossPct={0}
        clientVersion="1.6.2"
        serverMetrics={{
          version: "1.6.0",
          uptime_sec: 100,
          goroutines: 10,
          num_cpu: 2,
          alloc_mb: 10,
          sys_mb: 20,
          ws_clients: 1,
          db_messages: 5,
          load_high: false,
          ssh_log_available: false,
        }}
        telemetryHistory={[]}
        formatDuration={(s) => `${s}s`}
      />,
    );
    expect(noBannerHtml).not.toContain('data-testid="monitor-update-banner"');
    expect(noBannerHtml).toContain("Лог хоста auth.log не смонтирован");
  });

  it("Kanban v2 attachment file-key sealing binds to blob_id/file_id/epoch and never leaks plaintext key", () => {
    const roomKey = randomBytes(32);
    const fileKey = randomBytes(32);
    const blobId = "11111111-1111-4111-8111-111111111111";
    const fileId = "22222222-2222-4222-8222-222222222222";

    const sealed = sealKanbanFileKey(roomKey, fileKey, blobId, fileId, 3);
    expect(sealed).not.toContain(b64uEncode(fileKey));

    const unsealed = unsealKanbanFileKey(roomKey, sealed, blobId, fileId, 3);
    expect(b64uEncode(unsealed)).toBe(b64uEncode(fileKey));

    // Context binding checks (wrong blobId, wrong fileId, wrong epoch, wrong roomKey MUST fail)
    expect(() => unsealKanbanFileKey(roomKey, sealed, "99999999-9999-4999-8999-999999999999", fileId, 3)).toThrow();
    expect(() => unsealKanbanFileKey(roomKey, sealed, blobId, "other-file", 3)).toThrow();
    expect(() => unsealKanbanFileKey(roomKey, sealed, blobId, fileId, 4)).toThrow();
    expect(() => unsealKanbanFileKey(randomBytes(32), sealed, blobId, fileId, 3)).toThrow();

    const modalHtml = renderToStaticMarkup(
      <KanbanBoardModal
        isOpen={true}
        token="tok"
        selfUserId="u1"
        selfRole="admin"
        currentRoomKey={{ epoch: 3, key: roomKey }}
        roomKeysByEpoch={{ "3": b64uEncode(roomKey) }}
        members={[{ user_id: "u1", username: "alice", display_name: "Alice" }]}
        syncNonce={0}
        onClose={() => {}}
      />,
    );
    expect(modalHtml).toContain('data-testid="kanban-modal"');
    expect(modalHtml).toContain("Доска задач");
  });

  it("SecurityV2Panel shows audit log only to admins & OnboardingView renders Passkey login button", () => {
    const adminHtml = renderToStaticMarkup(<SecurityV2Panel token="tok" role="admin" />);
    expect(adminHtml).toContain('data-testid="security-v2-panel"');
    expect(adminHtml).toContain('data-testid="generate-recovery-codes-btn"');
    expect(adminHtml).toContain('data-testid="toggle-audit-logs-btn"');
    expect(adminHtml).toContain("FIPS 203 ML-KEM-1024");

    const memberHtml = renderToStaticMarkup(<SecurityV2Panel token="tok" role="member" />);
    expect(memberHtml).not.toContain('data-testid="toggle-audit-logs-btn"');

    const onboardingHtml = renderToStaticMarkup(
      <OnboardingView
        error={null}
        pendingTotp={null}
        onLogin={async () => {}}
        onPasskeyLogin={async () => {}}
        onStartRegister={async () => {}}
        onStartSetup={async () => {}}
        onVerifyTotp={async () => {}}
        onCompleteCaptcha={async () => ""}
        onCancelTotp={() => {}}
      />,
    );
    expect(onboardingHtml).toContain('data-testid="passkey-login-btn"');
  });

  it("CallStage renders active PTT pill & ChatComposer exposes message-input, send btn, and dismissible error bar", () => {
    const callHtml = renderToStaticMarkup(
      <CallStage
        callStatus="connected"
        callConnectedAt={Date.now()}
        iceState="connected"
        mediaE2eeActive={true}
        mediaE2eePending={false}
        callConnectionInfo={{ label: "Соединение установлено", hint: "", tone: "good" }}
        floatingCall={false}
        floatingPos={{ x: 16, y: 16 }}
        callStageHeight={240}
        remoteStreams={[]}
        peerUserId={null}
        memberMap={{}}
        streamAudioPrefs={{}}
        streamStats={{
          inRes: "",
          inFps: 0,
          inBitrateMbps: "0",
          inCodec: "",
          outRes: "",
          outFps: 0,
          outBitrateMbps: "0",
          outCodec: "",
          encoder: "",
          rttMs: 20,
        }}
        pingMs={20}
        screenOn={false}
        screenStream={null}
        camOn={false}
        micOn={true}
        pttActive={true}
        localStream={null}
        clientSettings={{ ...DEFAULT_CLIENT_SETTINGS, pushToTalk: true }}
        showStreamSettings={false}
        callInputDevices={[]}
        callDeviceError={null}
        p2pPendingOffer={null}
        p2pStatus={null}
        p2pReceivedFiles={[]}
        onSetFloatingCall={() => {}}
        onSetFloatingPos={() => {}}
        onSetCallStageHeight={() => {}}
        onRestartIce={async () => {}}
        onOpenFullscreen={() => {}}
        onOpenAudioContextMenu={() => {}}
        onToggleMic={() => {}}
        onToggleCam={async () => {}}
        onToggleScreenShare={async () => {}}
        onToggleStreamSettings={() => {}}
        onCloseStreamSettings={() => {}}
        onChangeCallInputDevice={async () => {}}
        onUpdateStreamSettings={() => {}}
        onSendP2PFile={() => {}}
        onOpenSoundpad={() => {}}
        onHangup={() => {}}
        onP2PDecision={() => {}}
        onRemoveP2PFile={() => {}}
      />,
    );
    expect(callHtml).toContain('data-testid="active-call-stage"');
    expect(callHtml).toContain('data-testid="ptt-status-pill"');
    expect(callHtml).toContain("PTT: В ЭФИРЕ");

    const composerHtml = renderToStaticMarkup(
      <ChatComposer
        sessionUserId="u1"
        token="tok"
        activeChannelId="general"
        members={[]}
        memberMap={{}}
        replyingTo={null}
        editingMsg={null}
        uploadingFile={false}
        uploadProgress={{
          id: "up-1",
          direction: "upload",
          fileName: "big.zip",
          phase: "error",
          loadedBytes: 0,
          totalBytes: 100,
          percent: 0,
          error: "network error",
        }}
        onDismissUploadProgress={() => {}}
        silentSend={false}
        onToggleSilentSend={() => {}}
        onCancelReplyEdit={() => {}}
        onSendText={async () => {}}
        onUploadFile={async () => true}
        onSendTyping={() => true}
        onOpenSoundpad={() => {}}
      />,
    );
    expect(composerHtml).toContain('data-testid="message-input"');
    expect(composerHtml).toContain('data-testid="composer-send-btn"');
    expect(composerHtml).toContain('data-testid="dismiss-upload-error-btn"');
  });
});
