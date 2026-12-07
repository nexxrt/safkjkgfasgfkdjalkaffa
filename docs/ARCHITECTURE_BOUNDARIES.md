# HyperCord architecture boundaries — Stage 0

Status: **normative target, migration incomplete**. Baseline: `7f374d419cd189dd8a7d368436ce1cfb3531c007` (v2.3.0). This document defines what is allowed in Core, not what the existing executable already guarantees. It takes precedence over older descriptions of the modular architecture where they describe built-ins as inseparable Core features. Existing routes, on-disk data, permissions, and behavior are unchanged by this stage.

## 1. Ownership

| Component | Owner | Boundary |
|---|---|---|
| Authentication and authorization | Core | Identity, authentication factors, policy decisions and enforcement |
| Users, roles, sessions | Core | Canonical identities, role grants, device/session lifecycle |
| E2EE and key management | Core | Key custody, encryption/decryption operations, protocol and trust decisions |
| Messages, channels, rooms | Core | Canonical conversation state, membership, ACL, message delivery |
| Voice, WebRTC | Core | P2P/SFU transport, call state, media security and permission enforcement |
| Basic file operations | Core | Authorized upload/download, encrypted blob transport, quotas and lifecycle |
| Network transport | Core | HTTP/WS transport, authenticated connections, event delivery |
| Basic application settings | Core | Identity/device/network/security preferences; generic module settings infrastructure only |
| Design system and UI Shell | Core | Generic components, slots, navigation, error boundaries, accessibility |
| Plugin Manager | Core | Discovery, manifest validation, dependency resolution, installation, activation, shutdown, version compatibility |
| Capability Broker | Core | Scoped, revocable authorization of every module operation; no ambient access |
| EventBus | Core | Versioned schemas, namespace and audience enforcement, bounded delivery |
| Module storage | Core | Namespaced storage API, quotas, lifecycle and migrations infrastructure; not feature schemas |
| Kanban | Hybrid module | Boards, tasks, reminders, comments, attachments and feature UI |
| Whiteboard | Hybrid module | Boards, elements, collaborative events and feature UI |
| Soundpad | Hybrid module | Sound library, playback trigger and sound UI; Core owns only generic authorized media primitives |
| MCP and bot management | Hybrid module | MCP protocol, tools, bot management UI and integration lifecycle; Core owns identity, authorization and crypto |
| Tamagotchi | Hybrid module | Pet logic, state, presentation; consumes authorized telemetry through a capability |
| Server monitoring | Hybrid module | Metrics presentation, polling, alerting and monitoring feature lifecycle; Core retains minimal health, security/audit instrumentation and authorized telemetry primitives |
| Repository Watcher | Separate module | Repository polling/webhooks, subscriptions and notifications; not a Core or default-bundle requirement; choose client/server/hybrid when implemented |

A hybrid package has coordinated client and server parts under one module identity. It is not a license to link its implementation into Core. An external integration may run server-only or client-only; its placement does not change the rules.

## 2. Mandatory invariants

The words MUST and MUST NOT are requirements for the target, not claims about v2.3.0.

| ID | Invariant | Observable completion criterion |
|---|---|---|
| B01 | Core MUST NOT import application modules. | No direct or transitive dependency on feature implementations in Core source/build graph; Core builds without their sources and artifacts. |
| B02 | Core MUST NOT contain feature-specific conditions, routes, events, settings, schemas or UI logic. | Generic registration and dispatch only; new module works without adding an ID, branch, route or UI callback to Core. Compatibility shims must be explicitly tracked and removed. |
| B03 | Modules MUST use public, versioned Core APIs only. | Version negotiation and compatibility tests; no private imports, unchecked callbacks or hidden runtime objects. |
| B04 | Modules MUST NOT access Core internal objects, DB or key material directly. | Isolated execution and storage; operations mediated by a capability broker that checks principal, grant, resource, action and current lifecycle state; negative tests attempt private access, unauthorized operations and key extraction. |
| B05 | Official modules MUST use the same contracts as third-party modules. | Identical validation, registration, permission checks, lifecycle and sandbox restrictions; no privileged `builtin` execution bypass. |
| B06 | Absence of any application module MUST NOT prevent Core startup. | Start a clean Core with zero packages; authenticate, send/receive messages, join voice and transfer files. Repeat with each official package missing. |
| B07 | Installing a module MUST NOT require modifying or rebuilding Core. | Install a previously unknown compatible package on an unchanged, already-built client/server; verify before/after Core artifact hashes and activate contributions. |
| B08 | Module failure MUST NOT cause the application to fail. | Fault injection: startup exception, crash, timeout, malformed output, resource exhaustion; Core stays usable and module becomes unavailable without cross-module corruption. |

These eight criteria are the exit gates for the later migration, not Stage 0 test results. Disabling a statically compiled feature is not equivalent to B06/B07. A UI error boundary alone is not B08. A typed interface or import rule alone is not a security sandbox (B04).

## 3. Allowed dependency direction and public surface

- Core implementation may depend on the public contract and infrastructure, never application modules. The product distribution/installer can select optional packages from configuration or a catalog; it is outside the Core implementation and must not link feature code into Core.
- A module may depend on its own code, approved libraries and the public contract only. Cross-module operations use declared dependencies and versioned, broker-mediated events/services, not imports of another module's implementation. SDK code must be independent of Core internals and application modules.
- Public SDK starts with `plugins/sdk/` (manifest schema and types). A future Go SDK is reserved at `server/pkg/moduleapi/v2/`; this path is not a claim that the Go SDK exists. `web/src/modules/contracts.ts` and `server/internal/modules/` are existing internal/mixed implementations, not unrestricted public APIs. API version 2.0 continues unchanged in Stage 0; any subsequent incompatible API change needs a separately specified version and compatibility policy.
- Public APIs expose immutable/validated DTOs, scoped operation handles and documented error semantics, not `*store.Store`, `*auth.Manager`, `*ws.Hub`, SQLite connections, React application state, room keys, recovery secrets or raw session bearer tokens. Cryptographic operations take opaque handles; even official modules do not receive the user's raw keys. Existing MCP bot identities and their explicit E2EE grants must preserve current trust and ACL semantics during migration, not become a generic key-export API.
- The broker derives module identity and authenticated user/server principal from trusted runtime context, not module-supplied IDs; verifies grants and resource ACL on every operation; denies by default, scopes and revokes capabilities at disable/uninstall/logout/permission change, and bounds payload sizes, concurrency and time. No implicit admin inheritance or plaintext delivery simply because a manifest requests a permission.
- Each module owns its feature state and schema, migrations and retention policies, using scoped storage and file APIs. The Core DB may implement the generic store but is never directly available to module code. Core owns shared message/channel/file identifiers; a module stores authorized references rather than taking ownership of canonical entities.
- UI Shell accepts declarative or isolated contributions (slots, commands, context actions, settings, accessibility metadata). It does not branch on feature IDs or pass crypto/session internals. Server extension points register namespaced routes/events/actions with broker checks; native/WebView bridges remain Core-owned and do not give modules privileged host access.

## 4. Packaging and failure boundaries

Official packages may be bundled by default but must be separately discoverable, versioned, installable, disableable and removable without a Core rebuild. They use the same manifest, package integrity/provenance checks, capabilities, lifecycle and isolation as third-party packages. Default selection belongs to distribution metadata, not hardcoded Core conditions. The target layout reserves `plugins/packages/<module-id>/` for package source and metadata, `server/modules/<module-id>/` and `web/src/features/<module-id>/` for module-owned source during extraction; these directories alone do not prove packaging or isolation. Package identity must be consistent across client/server parts. Existing IDs and persisted data must be migrated compatibly; the target does not prescribe a breaking rename.

Untrusted executable server code must run outside the Core process with bounded, authenticated IPC and restricted OS privileges, filesystem and network access. Client execution must not share the Core origin/JS realm or native bridge authority; use declarative UI or an isolated sandbox with a validated message protocol. The manager must contain failures, tear down subscriptions/routes/handles, bound queues and resources, and recover independently. Disable/remove stops new operations and revokes active handles; deletion of user data is a separate explicit policy, not an implicit side effect. Production design and sandbox threat model are later-stage deliverables; none is silently introduced here.

## 5. Verified v2.3.0 baseline and migration debt

| Area | Evidence in baseline | What remains |
|---|---|---|
| Backend composition | `server/internal/api/handlers.go` constructs `kanban.NewService`, `mcp.NewServer`, calls `SetKanbanService`; `modules_handlers.go:initModules` registers feature-specific handlers | Move feature wiring behind generic package activation; remove Core feature imports and ID checks |
| Persistence | `server/internal/store/sqlite.go` contains whiteboard/Kanban/MCP/bot/Soundpad state and methods; `kanban_v2.go`, `kanban_events.go`, `mcp_bots.go` in Core store package | Feature-owned schemas/migrations and broker storage; preserve existing DB contents |
| WebSocket and auth | `server/internal/ws/module_bindings.go` registers Whiteboard/Soundpad using `*Hub`, `*Client`, `hub.store`; `hub.go` checks `builtin.mcp`; `handlers.go` special-cases MCP tickets | Generic scoped dispatch and capability revocation; no module access to private host objects |
| Built-in lifecycle | `server/internal/modules/builtins.go` declares the built-ins and Soundpad; `registry.go` handles Soundpad migration; `plugins/README.md` documents reserved compiled capabilities | Separate packages, no built-in privileges; migrate legacy IDs/data without regressing existing installs |
| Client | `web/src/app/page.tsx` imports/dynamically loads feature modals and adapters; `web/src/modules/builtin-adapters.ts` uses feature-specific callbacks; `web/src/hooks/useWebSocketConnection.ts` handles Soundpad/Whiteboard; template/sidebar/settings/dialogs directly reference features | Generic slots, contribution registry, event subscriptions and capability API |
| Cryptographic coupling | `web/src/components/KanbanBoardModal.tsx` imports Core crypto/file helpers and accepts raw room-key arguments; `web/src/lib/mcp-admin.ts` imports crypto and chat internals | Opaque operation handles and separately authorized bot enrollment; no raw Core key access |
| Monitoring | `server/internal/api/platform_ws_handlers.go` conditions telemetry on `builtin.tamagotchi`; client `ServerMonitorModal.tsx` imports `TamagotchiPet.tsx` | Separate monitoring and pet features; preserve generic status/health/security telemetry in Core |
| Repository Watcher | No corresponding implementation found in `server/`, `web/src/`, `plugins/` during baseline search | Separate package if developed; no new dependency in Core |

The existing plugin SDK, scoped KV, EventBus and declarative plugins are useful migration foundations; they do not prove B01–B08. All eight invariants remain open until their completion criteria pass. Do not remove legacy compatibility code just to make the static guard green.

## 6. Stage 0 automated import guard

`scripts/architecture/boundaries.json` maps known module-owned source and records mixed files. All other `server/` and `web/src/` production source is treated as Core by default; reserved module directories are recognized. `legacy-imports.json` lists exact, existing forbidden source-to-target edges, not wildcard exemptions. A mixed file remains Core for the guard. On a PR the baseline can only shrink once this file exists on the base commit. New or obsolete exceptions fail the check. Review changes to the classification and scanner as architecture-sensitive changes; never relabel a Core file as a module to silence a violation.

Run from the repository root with Go and locked Web dependencies installed:

```sh
npm ci --prefix web
node --test scripts/architecture/check-boundaries.test.mjs
node scripts/architecture/check-boundaries.mjs
# On a PR, also compare against its actual base SHA:
ARCHITECTURE_BASE_SHA=<base-commit-sha> node scripts/architecture/check-boundaries.mjs
```

The existing required `CI / quality-gate` includes the Web job, which runs the guard and its tests. The scanner uses Go's standard parser and Next's locked bundled Babel parser for TS/TSX/JS. It resolves the current `@/` alias and relative imports, including re-exports, literal dynamic imports, type imports and CommonJS `require`. The guard is intentionally a direct source dependency ratchet, not a proof of runtime isolation: it cannot detect same-package Go references, indirect ambient runtime access, nonliteral loading, custom aliases, external packages, all feature-specific logic, or execution failures. Mixed locations in the inventory are an initial migration map, not an exhaustive listing of each specialized condition. New aliases, package roots and language boundaries must be added to the guard as they are introduced. Runtime acceptance tests in section 2 remain mandatory.
