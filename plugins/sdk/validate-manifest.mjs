#!/usr/bin/env node
/**
 * HyperCord Plugin Manifest Validator (API v2.0)
 * Zero-dependency validator mirroring server/internal/modules/manifest.go
 * and web/src/modules/validate-manifest.ts.
 *
 * Usage:
 *   node plugins/sdk/validate-manifest.mjs <manifest.json | directory> [...]
 */

import fs from "node:fs";
import path from "node:path";

const MODULE_ID_RE = /^[a-z][a-z0-9._-]{1,63}$/;
const SETTING_KEY_RE = /^[a-zA-Z][a-zA-Z0-9_.-]{0,47}$/;
const ACTION_NAME_RE = /^[a-zA-Z0-9._-]{1,48}$/;
const SEMVER_RE =
  /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;
const API_VER_RE = /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)(?:\.(0|[1-9]\d*))?$/;

const MAX_MANIFEST_BYTES = 128 * 1024;
const MAX_SETTINGS_FIELDS = 64;
const MAX_DEPENDENCIES = 32;

const VALID_PERMISSIONS = new Set([
  "events:subscribe",
  "events:emit",
  "channels:read",
  "channels:write",
  "messages:read",
  "messages:write",
  "voice:read",
  "files:read",
  "files:write",
  "ui:rail",
  "ui:command_palette",
  "ui:message_action",
  "ui:settings_tab",
  "storage:module",
  "server:kv",
  "server:routes",
  "server:ws",
  "server:webhook",
  "mcp:tools",
  "telemetry:read",
]);

const CLIENT_ONLY_PERMS = new Set([
  "ui:rail",
  "ui:command_palette",
  "ui:message_action",
  "ui:settings_tab",
  "storage:module",
]);

const SERVER_ONLY_PERMS = new Set([
  "server:kv",
  "server:routes",
  "server:ws",
  "server:webhook",
  "mcp:tools",
  "events:emit",
]);

const VALID_SLOTS = new Set(["", "rail", "modal", "panel", "widget", "settings_tab", "background"]);
const VALID_CATEGORIES = new Set(["", "core_ext", "collaboration", "integration", "monitoring", "custom"]);

function isRecord(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function permissionAllowedForKind(kind, perm) {
  if (!VALID_PERMISSIONS.has(perm)) return false;
  if (CLIENT_ONLY_PERMS.has(perm)) return kind === "client" || kind === "hybrid";
  if (SERVER_ONLY_PERMS.has(perm)) return kind === "server" || kind === "hybrid";
  return kind === "client" || kind === "server" || kind === "hybrid";
}

function validateWebhookUrl(rawUrl) {
  let u;
  try {
    u = new URL(rawUrl);
  } catch {
    return `invalid webhook_url "${rawUrl}"`;
  }
  if (u.protocol !== "https:") return `webhook_url must use https:// (got ${u.protocol})`;
  if (u.username || u.password) return "webhook_url must not contain embedded credentials";
  const host = u.hostname.toLowerCase();
  if (!host || host === "localhost" || host.endsWith(".localhost") || host === "127.0.0.1" || host === "::1") {
    return `webhook_url host "${host}" is loopback/forbidden`;
  }
  return null;
}

export function validateManifestObject(m) {
  const errors = [];
  if (!isRecord(m)) {
    return ["manifest root must be a JSON object"];
  }
  if (Buffer.byteLength(JSON.stringify(m), "utf8") > MAX_MANIFEST_BYTES) {
    errors.push(`manifest exceeds ${MAX_MANIFEST_BYTES} bytes`);
  }

  if (typeof m.id !== "string" || !MODULE_ID_RE.test(m.id)) {
    errors.push(`invalid id "${String(m.id ?? "")}" (must match ${MODULE_ID_RE})`);
  } else if (m.id.startsWith("builtin.")) {
    errors.push(`reserved prefix "builtin." is not allowed for third-party/removable plugins ("${m.id}")`);
  }

  const name = typeof m.name === "string" ? m.name.trim() : "";
  if (!name || name.length > 64) {
    errors.push("name must be 1..64 characters");
  }
  if (m.description !== undefined && (typeof m.description !== "string" || m.description.trim().length > 280)) {
    errors.push("description must be a string <= 280 characters");
  }
  if (typeof m.version !== "string" || !SEMVER_RE.test(m.version)) {
    errors.push(`invalid SemVer version "${String(m.version ?? "")}"`);
  }
  if (typeof m.api_version !== "string" || m.api_version.trim() !== m.api_version || !API_VER_RE.test(m.api_version)) {
    errors.push(`invalid api_version "${String(m.api_version ?? "")}"`);
  } else if (API_VER_RE.exec(m.api_version)[1] !== "2") {
    errors.push(`incompatible api_version "${m.api_version}" (HyperCord Core requires 2.x)`);
  }
  if (m.builtin === true) {
    errors.push("plugin manifest cannot set builtin: true");
  }
  if (m.category !== undefined && !VALID_CATEGORIES.has(String(m.category))) {
    errors.push(`unsupported category "${String(m.category)}"`);
  }

  const kind = m.kind;
  const ep = isRecord(m.entrypoints) ? m.entrypoints : {};
  if (!isRecord(m.entrypoints)) errors.push("entrypoints must be an object");
  if (ep.client !== undefined && !isRecord(ep.client)) errors.push("entrypoints.client must be an object");
  if (ep.server !== undefined && !isRecord(ep.server)) errors.push("entrypoints.server must be an object");
  if (kind === "client") {
    if (!ep.client) errors.push("client plugin must declare entrypoints.client");
    if (ep.server) errors.push("client plugin cannot declare entrypoints.server");
  } else if (kind === "server") {
    if (!ep.server) errors.push("server plugin must declare entrypoints.server");
    if (ep.client) errors.push("server plugin cannot declare entrypoints.client");
  } else if (kind === "hybrid") {
    if (!ep.client || !ep.server) errors.push("hybrid plugin must declare both entrypoints.client and entrypoints.server");
  } else {
    errors.push(`unsupported kind "${String(kind ?? "")}" (want client | server | hybrid)`);
  }

  const permSet = new Set();
  if (m.permissions !== undefined) {
    if (!Array.isArray(m.permissions)) {
      errors.push("permissions must be an array");
    } else {
      for (const p of m.permissions) {
        if (!VALID_PERMISSIONS.has(p)) {
          errors.push(`unknown permission "${String(p)}"`);
        } else if (!permissionAllowedForKind(kind, p)) {
          errors.push(`permission "${p}" is not allowed for kind "${kind}"`);
        }
        permSet.add(p);
      }
    }
  }

  const declaredServerActions = new Set();
  if (isRecord(ep.server)) {
    if (ep.server.actions !== undefined && !Array.isArray(ep.server.actions)) {
      errors.push("entrypoints.server.actions must be an array");
    } else if (Array.isArray(ep.server.actions)) {
      for (const act of ep.server.actions) {
        if (typeof act !== "string" || !ACTION_NAME_RE.test(act)) {
          errors.push(`invalid server action "${String(act)}"`);
        } else {
          declaredServerActions.add(act);
        }
      }
    }
    if (ep.server.webhook_url) {
      if (!permSet.has("server:webhook")) {
        errors.push('webhook_url requires permission "server:webhook"');
      }
      const urlErr = validateWebhookUrl(ep.server.webhook_url);
      if (urlErr) errors.push(urlErr);
    }
  }

  if (isRecord(ep.client)) {
    const ce = ep.client;
    if (!VALID_SLOTS.has(ce.slot ?? "")) {
      errors.push(`unsupported client slot "${String(ce.slot)}"`);
    }
    const vt = ce.view_type ?? "declarative";
    if (vt !== "declarative" && !(m.id === "plugin.soundpad" && vt === "builtin" && ce.builtin_view === "soundpad")) {
      errors.push(`unsupported client view_type "${String(vt)}" (third-party plugins must use "declarative")`);
    }
    if (typeof ce.declarative_markdown === "string" && ce.declarative_markdown.length > 8192) {
      errors.push("declarative_markdown exceeds 8192 characters");
    }
    if (ce.actions !== undefined && !Array.isArray(ce.actions)) {
      errors.push("entrypoints.client.actions must be an array");
    } else if (Array.isArray(ce.actions)) {
      const seen = new Set();
      for (const ca of ce.actions) {
        if (!isRecord(ca) || typeof ca.id !== "string" || !ACTION_NAME_RE.test(ca.id) || seen.has(ca.id)) {
          errors.push(`invalid or duplicate client action id "${String(ca?.id ?? "")}"`);
          continue;
        }
        seen.add(ca.id);
        if (typeof ca.label !== "string" || !ca.label.trim() || ca.label.trim().length > 64) {
          errors.push(`client action "${ca.id}" label must be 1..64 characters`);
        }
        if (ca.server_action && !declaredServerActions.has(ca.server_action)) {
          errors.push(`client action "${ca.id}" references undeclared server_action "${ca.server_action}"`);
        }
        if (ca.event_topic && typeof m.id === "string" && !String(ca.event_topic).startsWith(`mod.${m.id}.`)) {
          errors.push(`client action "${ca.id}" event_topic must start with "mod.${m.id}."`);
        }
      }
    }
  }

  if (m.dependencies !== undefined && !Array.isArray(m.dependencies)) {
    errors.push("dependencies must be an array");
  } else if (Array.isArray(m.dependencies)) {
    if (m.dependencies.length > MAX_DEPENDENCIES) errors.push("too many dependencies");
    const seen = new Set();
    for (const dep of m.dependencies) {
      if (!isRecord(dep) || typeof dep.id !== "string" || !MODULE_ID_RE.test(dep.id) || dep.id === m.id || seen.has(dep.id)) {
        errors.push(`invalid dependency "${String(dep?.id ?? "")}"`);
      }
      seen.add(dep?.id);
    }
  }

  if (m.settings_schema !== undefined && !Array.isArray(m.settings_schema)) {
    errors.push("settings_schema must be an array");
  } else if (Array.isArray(m.settings_schema)) {
    if (m.settings_schema.length > MAX_SETTINGS_FIELDS) errors.push("too many settings_schema fields");
    const seen = new Set();
    for (const f of m.settings_schema) {
      if (!isRecord(f) || typeof f.key !== "string" || !SETTING_KEY_RE.test(f.key) || seen.has(f.key)) {
        errors.push(`invalid or duplicate setting key "${String(f?.key ?? "")}"`);
        continue;
      }
      seen.add(f.key);
      if (!["boolean", "string", "number", "select"].includes(f.type)) {
        errors.push(`invalid setting type "${String(f.type)}" for "${f.key}"`);
      }
      if (f.secret) {
        if (f.type !== "string") errors.push(`secret setting "${f.key}" must have type "string"`);
        if (f.default !== undefined && f.default !== "") {
          errors.push(`secret setting "${f.key}" must not embed a default value`);
        }
      }
      if (f.type === "select" && (!Array.isArray(f.options) || f.options.length === 0)) {
        errors.push(`select setting "${f.key}" must declare non-empty options`);
      }
    }
  }

  return errors;
}

function collectManifestFiles(targets) {
  const files = [];
  for (const rawTarget of targets) {
    const abs = path.resolve(rawTarget);
    const st = fs.statSync(abs);
    if (st.isFile()) {
      files.push(abs);
    } else if (st.isDirectory()) {
      for (const entry of fs.readdirSync(abs, { withFileTypes: true })) {
        const child = path.join(abs, entry.name);
        if (entry.isDirectory()) {
          files.push(...collectManifestFiles([child]));
        } else if (entry.isFile() && entry.name === "manifest.json") {
          files.push(child);
        }
      }
    }
  }
  return files;
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1"));

if (isMain) {
  const args = process.argv.slice(2);
  if (args.length === 0) {
    console.error("Usage: node plugins/sdk/validate-manifest.mjs <manifest.json | dir> [...]");
    process.exit(2);
  }
  const files = collectManifestFiles(args);
  if (files.length === 0) {
    console.error("No manifest.json files found.");
    process.exit(2);
  }
  let failed = 0;
  for (const file of files) {
    try {
      const parsed = JSON.parse(fs.readFileSync(file, "utf8"));
      const errs = validateManifestObject(parsed);
      if (errs.length > 0) {
        failed++;
        console.error(`FAIL ${path.relative(process.cwd(), file)}:`);
        for (const e of errs) console.error(`  - ${e}`);
      } else {
        console.log(`OK   ${path.relative(process.cwd(), file)} (${parsed.id}@${parsed.version}, kind=${parsed.kind})`);
      }
    } catch (err) {
      failed++;
      console.error(`FAIL ${path.relative(process.cwd(), file)}: ${err.message}`);
    }
  }
  process.exit(failed > 0 ? 1 : 0);
}
