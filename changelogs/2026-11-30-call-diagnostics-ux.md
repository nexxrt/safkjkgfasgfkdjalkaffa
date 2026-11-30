# Call device selection and connection guidance

- **Reason:** The call controls showed raw ICE state and required opening general settings to select capture devices.
- **Affected components:** `web/src/app/page.tsx`, `web/src/lib/call-diagnostics.ts`, and its unit tests.
- **Before:** Audio/video input preferences were available in general settings, but not directly in call controls. The call header displayed an untranslated ICE state without actionable connection guidance.
- **After:** The in-call controls enumerate microphones and cameras, persist selections in existing local client settings, and replace the active track when one is currently being sent. A call status panel explains ICE states and gives network/TURN troubleshooting guidance.
- **Security/privacy impact:** Device enumeration and media capture remain browser-local. The change adds no telemetry, server requests, permissions, or signaling fields; it does not alter E2EE or the call protocol. Device IDs use the existing `hc_client_settings` local-storage preference.
- **Checks:** Focused call diagnostics tests passed (4/4); `npm run typecheck` passed; `npm test` passed (111 Vitest tests and 14 Node security tests); `npm run build` passed.
- **Limitations:** Browser permissions may hide device names until capture is granted. The displayed ICE state describes the current peer connection, not a numeric media-quality score or all peers in a mesh call. Browser-driven microphone/camera switching was not exercised in UI E2E.
- **Manual actions:** None.
