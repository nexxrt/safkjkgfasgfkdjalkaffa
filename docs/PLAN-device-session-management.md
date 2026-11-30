# Device and session management plan

## Original request

Add a minimal vertical slice for the current user's active devices/sessions: list active devices and revoke a selected device while preserving existing authentication guarantees. Do not add new login notifications unless a separate notification system is required.

## Acceptance criteria

- [x] `GET /api/devices` is authenticated and returns only unrevoked devices that have at least one unexpired session for the current user.
- [x] The response identifies the current device and the count of active sessions for each device.
- [x] `DELETE /api/devices/{id}` revokes only a device owned by the authenticated user.
- [x] Revocation deletes all device sessions and push registration, revokes outstanding WebSocket tickets, and disconnects the device.
- [x] Web security settings show active devices and revoke them.
- [x] Targeted Go/API tests pass.
- [x] Web typecheck passes.
- [x] Direct documentation and changelog are complete.

## Scope

- Existing `devices` and `sessions` SQLite tables.
- Existing authenticated REST and WebSocket revocation path.
- Existing Security settings tab.
- No new notification subsystem or new login notification behavior.
- No call UI changes.
- No PR creation.

## Status

- [x] Inspected SPEC, auth manager, store, REST handlers, WebSocket hub and settings UI.
- [x] Added active-device store query and current-device/session-count response fields.
- [x] Added active-device management UI.
- [x] Added focused API authorization/list/revoke regression coverage.
- [x] Run targeted checks and record results.

## Verification

- `cd server && go test ./internal/api ./internal/store` — passed.
- `cd web && npm ci --no-audit --no-fund && npm run typecheck` — passed.
- `git diff --check` — passed.

## Remaining blocker

None identified: the existing session token table supports safe revocation by device, with hashed token storage and server-side validation.
