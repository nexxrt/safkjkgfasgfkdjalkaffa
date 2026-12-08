import { describe, expect, it } from "vitest";
import {
  DEFAULT_PROFILE_FIELDS,
  extractProfileFromMember,
  stripProfileSettings,
} from "./profile-settings";

describe("profile-settings isolation across accounts", () => {
  it("strips profile keys before storing device-level settings", () => {
    const raw = {
      audioInputId: "mic-1",
      chatMode: "compact",
      displayName: "AccountA",
      bio: "Secret bio A",
      avatarColor: "#ed4245",
      avatarUrl: "data:image/webp;base64,AAA",
      statusText: "Busy",
      statusColor: "#ef4444",
    };

    const persisted = stripProfileSettings(raw);
    expect(persisted).toEqual({
      audioInputId: "mic-1",
      chatMode: "compact",
    });
    expect("displayName" in persisted).toBe(false);
    expect("avatarUrl" in persisted).toBe(false);
  });

  it("resets profile cleanly when switching from Account A to Account B", () => {
    const accountA = extractProfileFromMember({
      user_id: "u-a",
      username: "alice",
      display_name: "Alice Custom",
      bio: "Alice bio",
      avatar_color: "#22c55e",
      avatar_url: "data:image/png;base64,123",
      status_text: "Online A",
      status_color: "#22c55e",
    });
    expect(accountA.displayName).toBe("Alice Custom");

    const accountB = extractProfileFromMember({
      user_id: "u-b",
      username: "bob",
      display_name: "",
      bio: "",
      avatar_color: "",
      avatar_url: "",
      status_text: "",
      status_color: "",
    });
    expect(accountB).toEqual(DEFAULT_PROFILE_FIELDS);

    const unknownMember = extractProfileFromMember(undefined);
    expect(unknownMember).toEqual(DEFAULT_PROFILE_FIELDS);
  });
});
