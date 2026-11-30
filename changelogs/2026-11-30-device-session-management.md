# 2026-11-30 - Active device and session management

## Change

Added a minimal active-device view to the existing Security settings tab. `GET /api/devices` now returns only devices that belong to the authenticated user and have at least one unexpired session, including the active-session count and whether the device is current.

The existing `DELETE /api/devices/{id}` ownership check and revocation path now manage this vertical slice end to end: device sessions and push registration are deleted, outstanding WebSocket tickets are revoked and the device WebSocket is disconnected.

## Security impact

- No public token values or push credentials are returned.
- No cross-user revoke is possible: missing foreign devices return `404`.
- Expired sessions are excluded from active-device listings.
- Revoking the current device explicitly returns the Web client to logged-out state.
- No new login notification or notification infrastructure was added.

## Tests

- Added focused API coverage for active-device filtering, current-device marking, session-count reporting, cross-user revoke rejection and revocation of all sessions.
- `cd server && go test ./internal/api ./internal/store` passed.
- `cd web && npm ci --no-audit --no-fund && npm run typecheck` passed.
