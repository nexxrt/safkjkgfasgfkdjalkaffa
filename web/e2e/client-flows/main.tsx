import React, { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { runModuleContributionFlow } from "./module-contributions";
import { runModuleCatalogRoutingFlow } from "./module-catalog-routing";
import { runModuleCallContributionsFlow } from "./module-call-contributions";
import { runModuleWidgetSlotFlow } from "./module-widget-slot";
import { runWidgetPresentationFlow } from "./widget-presentation";
import { runWidgetPresentationCapabilityFlow } from "./widget-presentation-capability";
import { runWidgetPresentationSessionFlow } from "./widget-presentation-session";
import { runSignedWidgetPackageFlow } from "./widget-package-verification";
import { runSignedWidgetInstallationFlow } from "./widget-package-installation";

import { TypingIndicatorBar } from "../../src/components/chat/TypingIndicatorBar";
import { CallDurationTimer } from "../../src/components/call/CallDurationTimer";
import { ChatComposer, type ChatComposerHandle } from "../../src/components/chat/ChatComposer";
import { runLocalManifestRetentionFlow } from "./local-manifest-retention";
import { runClientManifestAdmissionFlow } from "./client-manifest-admission";
import {
  clearDecryptedImageCache,
  getCachedImageUrl,
  getDecryptedImageCacheSize,
  setCachedImageUrl,
} from "../../src/lib/decrypted-image-cache";
import { clearSessionClientStorage } from "../../src/lib/session-cleanup";

declare global {
  interface Window {
    runClientFlowsE2E?: () => Promise<{ ok: boolean; checks: string[] }>;
    unmountClientFlowsFixture?: () => void;
  }
}

const members = [
  { user_id: "u1", username: "alice", role: "admin", identity_pubkey: "k1", online: true, status_text: "", status_color: "#5865F2", online_device_ids: ["dev-1"] },
  { user_id: "u2", username: "bob", role: "member", identity_pubkey: "k2", online: true, status_text: "", status_color: "#5865F2", online_device_ids: ["dev-2"] },
];
const memberMap = Object.fromEntries(members.map((m) => [m.user_id, m]));

function App() {
  const [channelId, setChannelId] = useState("general");
  const [typingNames, setTypingNames] = useState<string[]>([]);
  const [callConnectedAt, setCallConnectedAt] = useState<number | null>(null);
  const [sentTexts, setSentTexts] = useState<string[]>([]);
  const [typingEvents, setTypingEvents] = useState<Array<{ channelId: string; active: boolean }>>([]);
  const composerRef = useRef<ChatComposerHandle | null>(null);

  const stateRef = useRef({
    channelId,
    typingNames,
    sentTexts,
    typingEvents,
    setChannelId,
    setTypingNames,
    setCallConnectedAt,
    composerRef,
  });
  stateRef.current = {
    channelId,
    typingNames,
    sentTexts,
    typingEvents,
    setChannelId,
    setTypingNames,
    setCallConnectedAt,
    composerRef,
  };

  useEffect(() => {
    const waitFor = async (cond: () => boolean, label: string) => {
      const deadline = Date.now() + 6_000;
      while (Date.now() < deadline) {
        if (cond()) return;
        await new Promise((r) => setTimeout(r, 25));
      }
      throw new Error(`Timed out waiting for ${label}`);
    };

    window.runClientFlowsE2E = async () => {
      const checks: string[] = [];
      checks.push(...await runModuleContributionFlow());
      checks.push(...await runModuleCatalogRoutingFlow());
      checks.push(...await runModuleCallContributionsFlow());
      checks.push(...await runModuleWidgetSlotFlow());
      checks.push(...await runWidgetPresentationFlow());
      checks.push(...await runWidgetPresentationCapabilityFlow());
      checks.push(...await runWidgetPresentationSessionFlow());
      checks.push(...await runSignedWidgetPackageFlow());
      checks.push(...await runSignedWidgetInstallationFlow());

      // 1. Typing indicator bar renders active typers and hides when cleared
      stateRef.current.setTypingNames(["alice"]);
      await waitFor(
        () => (document.querySelector('[data-testid="typing-indicator"]')?.textContent || "").includes("alice печатает"),
        "typing indicator alice",
      );
      checks.push("typing-indicator-bar-active");

      stateRef.current.setTypingNames([]);
      await waitFor(
        () => (document.querySelector('[data-testid="typing-indicator"]')?.textContent || "").trim() === "",
        "typing indicator cleared",
      );
      checks.push("typing-indicator-bar-cleared");

      // 2. ChatComposer typing emits channel-scoped events & slash command suggestion & send
      const textarea = document.querySelector<HTMLTextAreaElement>('textarea[data-testid="message-input"]');
      if (!textarea) throw new Error("ChatComposer textarea missing");
      const nativeSetter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")?.set;
      nativeSetter?.call(textarea, "/");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
      await waitFor(() => document.body.innerText.includes("/shrug"), "slash autocomplete");
      checks.push("composer-slash-autocomplete");

      nativeSetter?.call(textarea, "hello modular world");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
      await waitFor(() => stateRef.current.typingEvents.some((e) => e.channelId === "general" && e.active), "typing active event");
      checks.push("composer-emits-channel-typing");

      const sendBtn = document.querySelector<HTMLButtonElement>('button[data-testid="composer-send-btn"]');
      if (!sendBtn) throw new Error("composer-send-btn missing");
      sendBtn.click();
      await waitFor(() => stateRef.current.sentTexts.includes("hello modular world"), "composer sent text");
      checks.push("composer-send-message");

      // 3. CallDurationTimer mounts and ticks locally
      stateRef.current.setCallConnectedAt(Date.now() - 2500);
      await waitFor(() => Boolean(document.querySelector('[data-testid="call-timer"]')), "call timer rendered");
      checks.push("call-duration-timer");
      checks.push(...await runLocalManifestRetentionFlow());
      checks.push(...await runClientManifestAdmissionFlow());

      // 4. Logout clears decrypted image cache and account localStorage keys
      localStorage.setItem("hc_web_session", JSON.stringify({ token: "secret" }));
      localStorage.setItem("hc_draft_general", "draft");
      localStorage.setItem("hc_client_settings", JSON.stringify({ fontSize: "md" }));
      const blobUrl = URL.createObjectURL(new Blob(["test"], { type: "image/png" }));
      setCachedImageUrl("blob-x", blobUrl);
      if (getDecryptedImageCacheSize() !== 1) throw new Error("expected cached image");
      clearDecryptedImageCache();
      clearSessionClientStorage(localStorage);
      if (getCachedImageUrl("blob-x") !== null || getDecryptedImageCacheSize() !== 0) {
        throw new Error("decrypted image cache was not cleared");
      }
      if (localStorage.getItem("hc_web_session") !== null || localStorage.getItem("hc_draft_general") !== null) {
        throw new Error("session storage keys not cleared");
      }
      if (localStorage.getItem("hc_client_settings") === null) {
        throw new Error("hc_client_settings should be preserved");
      }
      checks.push("logout-cache-storage-wipe");

      return { ok: true, checks };
    };
  }, []);

  return (
    <div style={{ padding: 16 }}>
      <CallDurationTimer callStatus={callConnectedAt ? "connected" : "idle"} callConnectedAt={callConnectedAt} />
      <TypingIndicatorBar typingNames={typingNames} />
      <ChatComposer
        ref={composerRef}
        sessionUserId="u1"
        token="synthetic-token"
        activeChannelId={channelId}
        members={members}
        memberMap={memberMap}
        replyingTo={null}
        editingMsg={null}
        uploadingFile={false}
        silentSend={false}
        onToggleSilentSend={() => {}}
        onCancelReplyEdit={() => {}}
        onSendText={async (text) => {
          setSentTexts((prev) => [...prev, text]);
        }}
        onUploadFile={async () => true}
        onSendTyping={(ch, active) => {
          setTypingEvents((prev) => [...prev, { channelId: ch, active }]);
          return true;
        }}
        onOpenSoundpad={() => {}}
      />
    </div>
  );
}

const root = createRoot(document.getElementById("root")!);
root.render(<App />);
window.unmountClientFlowsFixture = () => root.unmount();
