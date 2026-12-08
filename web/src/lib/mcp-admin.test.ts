import { describe, expect, it } from "vitest";
import {
  ADMIN_ONLY_SCOPES,
  ALL_MCP_SCOPES,
  MCP_PRESET_SCOPES,
  buildCompositeMcpKey,
  buildCreateBotPayload,
  buildCreateMCPKeyPayload,
  buildMcpConnectionSnippets,
  buildUpdateBotPayload,
  filterAssignableScopes,
  formatKeyFingerprint,
  generateLocalMcpE2EEKeypair,
  getPresetsForRole,
  isAdminOnlyScope,
  normalizeHexColor,
  resolveKeyStatus,
  scopesIncludeChat,
  type MCPAPIKeyRecord,
} from "./mcp-admin";

describe("mcp-admin domain helpers", () => {
  it("keeps full parity with backend scopes and presets", () => {
    expect(ALL_MCP_SCOPES).toHaveLength(19);
    expect(MCP_PRESET_SCOPES.admin).toEqual([...ALL_MCP_SCOPES]);
    expect(MCP_PRESET_SCOPES.bot).toContain("chat:write");
    expect(MCP_PRESET_SCOPES.bot).not.toContain("users:write");
    expect(MCP_PRESET_SCOPES.bot).not.toContain("keys:admin");
    expect(MCP_PRESET_SCOPES.kanban).toEqual([
      "kanban:read",
      "kanban:write",
      "users:read",
      "platform:read",
    ]);
  });

  it("enforces admin-only scope boundaries by role", () => {
    for (const s of ADMIN_ONLY_SCOPES) {
      expect(isAdminOnlyScope(s)).toBe(true);
    }
    expect(isAdminOnlyScope("kanban:write")).toBe(false);

    expect(getPresetsForRole("admin")).toEqual(["readonly", "kanban", "bot", "operator", "admin"]);
    expect(getPresetsForRole("member")).toEqual(["readonly", "kanban", "bot"]);
    expect(getPresetsForRole("bot")).toEqual(["readonly", "kanban", "bot"]);

    const mixed = [
      "kanban:read",
      "users:write",
      "bots:write",
      "channels:write",
      "keys:admin",
      "chat:write",
      "unknown:scope",
      "chat:write",
    ];
    expect(filterAssignableScopes("member", mixed)).toEqual(["kanban:read", "chat:write"]);
    expect(filterAssignableScopes("bot", mixed)).toEqual(["kanban:read", "chat:write"]);
    expect(filterAssignableScopes("admin", mixed)).toEqual([
      "kanban:read",
      "users:write",
      "bots:write",
      "channels:write",
      "keys:admin",
      "chat:write",
    ]);
  });

  it("resolves active, revoked, and expired key statuses accurately", () => {
    const base: MCPAPIKeyRecord = {
      key_id: "k1",
      name: "ci-agent",
      key_prefix: "hcmcp_00000001",
      owner_user_id: "u1",
      scopes: ["kanban:read"],
      allowed_channels: [],
      created_by: "u1",
      created_at: 1000,
    };

    expect(resolveKeyStatus(base, 2000)).toBe("active");
    expect(resolveKeyStatus({ ...base, expires_at: 2500 }, 2000)).toBe("active");
    expect(resolveKeyStatus({ ...base, expires_at: 2000 }, 2000)).toBe("expired");
    expect(resolveKeyStatus({ ...base, revoked_at: 1500, expires_at: 1800 }, 2000)).toBe("revoked");
  });

  it("validates and builds create MCP key payloads", () => {
    const valid = buildCreateMCPKeyPayload({
      name: "  Kanban Worker  ",
      ownerUserId: "u-admin",
      ownerRole: "admin",
      scopes: ["kanban:read", "kanban:write", "kanban:read"],
      allowedChannels: ["general", "ops", "general"],
      expiresInHours: 168,
    });
    expect(valid).toEqual({
      ok: true,
      payload: {
        name: "Kanban Worker",
        owner_user_id: "u-admin",
        scopes: ["kanban:read", "kanban:write"],
        allowed_channels: ["general", "ops"],
        expires_in_hours: 168,
      },
    });

    expect(
      buildCreateMCPKeyPayload({
        name: "   ",
        ownerUserId: "u1",
        ownerRole: "admin",
        scopes: ["kanban:read"],
      }).ok,
    ).toBe(false);

    expect(
      buildCreateMCPKeyPayload({
        name: "Bad Scope",
        ownerUserId: "u-member",
        ownerRole: "member",
        scopes: ["kanban:read", "keys:admin"],
      }).ok,
    ).toBe(false);

    expect(
      buildCreateMCPKeyPayload({
        name: "No Scopes",
        ownerUserId: "u-admin",
        ownerRole: "admin",
        scopes: [],
      }).ok,
    ).toBe(false);

    expect(
      buildCreateMCPKeyPayload({
        name: "Bad Expiry",
        ownerUserId: "u-admin",
        ownerRole: "admin",
        scopes: ["kanban:read"],
        expiresInHours: 0,
      }).ok,
    ).toBe(false);
  });

  it("validates create and update bot payloads without admin escalation", () => {
    const created = buildCreateBotPayload({
      username: " triage_bot ",
      displayName: " Triage Assistant ",
      description: " Helps with kanban cards ",
      avatarColor: "invalid-color",
      allowedChannels: ["ch-1", "ch-1"],
      scopes: [...MCP_PRESET_SCOPES.bot],
    });
    expect(created).toEqual({
      ok: true,
      payload: {
        username: "triage_bot",
        display_name: "Triage Assistant",
        description: "Helps with kanban cards",
        avatar_color: "#22c55e",
        allowed_channels: ["ch-1"],
        scopes: [...MCP_PRESET_SCOPES.bot],
      },
    });

    expect(
      buildCreateBotPayload({
        username: "a",
        scopes: ["chat:read"],
      }).ok,
    ).toBe(false);

    expect(
      buildCreateBotPayload({
        username: "bad bot",
        scopes: ["chat:read"],
      }).ok,
    ).toBe(false);

    expect(
      buildCreateBotPayload({
        username: "priv_bot",
        scopes: ["chat:read", "bots:write"],
      }).ok,
    ).toBe(false);

    expect(normalizeHexColor("#AbC123")).toBe("#AbC123");
    expect(normalizeHexColor("blue", "#5865F2")).toBe("#5865F2");

    const updated = buildUpdateBotPayload({
      enabled: false,
      scopes: ["kanban:read", "kanban:write"],
    });
    expect(updated).toEqual({
      ok: true,
      payload: {
        enabled: false,
        scopes: ["kanban:read", "kanban:write"],
      },
    });

    expect(
      buildUpdateBotPayload({
        scopes: ["channels:write"],
      }).ok,
    ).toBe(false);
  });

  it("builds MCP connection snippets and fingerprints cleanly", () => {
    const syntheticValue = "hcmcp_" + "a".repeat(8) + "_" + "b".repeat(32);
    const snippets = buildMcpConnectionSnippets("https://chat.example.test/", syntheticValue);
    expect(snippets.curlCmd).toContain("https://chat.example.test/mcp");
    expect(snippets.curlCmd).toContain(syntheticValue);
    expect(snippets.powershellCmd).toContain("Invoke-RestMethod");
    const parsed = JSON.parse(snippets.stdioConfigJson);
    expect(parsed.mcpServers.hypercord.command).toBe("hypercord-mcp");
    expect(parsed.mcpServers.hypercord.env.HYPERCORD_URL).toBe("https://chat.example.test");
    expect(parsed.mcpServers.hypercord.env.HYPERCORD_MCP_API_KEY).toBe(syntheticValue);

    const parsedHttp = JSON.parse(snippets.httpConfigJson);
    expect(parsedHttp.mcpServers.hypercord.url).toBe("https://chat.example.test/mcp");
    expect(parsedHttp.mcpServers.hypercord.headers.Authorization).toBe(`Bearer ${syntheticValue}`);

    const pair = generateLocalMcpE2EEKeypair();
    expect(pair.seedB64.length).toBeGreaterThanOrEqual(40);
    expect(pair.pubkeyB64.length).toBeGreaterThanOrEqual(40);
    const composite = buildCompositeMcpKey(syntheticValue, pair.seedB64);
    expect(composite.startsWith("hcmcp2_")).toBe(true);
    expect(composite.endsWith(`.${pair.seedB64}`)).toBe(true);

    const e2eeSnippets = buildMcpConnectionSnippets("https://chat.example.test/", syntheticValue, composite);
    expect(e2eeSnippets.httpConfigJson).not.toContain(pair.seedB64);
    expect(e2eeSnippets.curlCmd).not.toContain(pair.seedB64);
    expect(JSON.parse(e2eeSnippets.stdioConfigJson).mcpServers.hypercord.env.HYPERCORD_MCP_API_KEY).toBe(composite);
    expect(e2eeSnippets.kanbanBotEnv).toContain(`HYPERCORD_MCP_API_KEY=${composite}`);
    expect(scopesIncludeChat(["kanban:read"])).toBe(false);
    expect(scopesIncludeChat(["chat:read"])).toBe(true);

    expect(formatKeyFingerprint("aaaa1111bbbb2222cccc3333")).toBe("aaaa1111...cc3333");
    expect(formatKeyFingerprint("shortkey")).toBe("shortkey");
  });
});
