# Nightly browser E2E

## Reason

The existing Firefox browser E2E scenarios were not part of nightly CI, leaving P2P, media, server file transfer and chat virtualization outside the scheduled browser regression run.

## Changes

- Added the existing `test:e2e:p2p`, `test:e2e:media`, `test:e2e:file` and `test:e2e:chat-virtualization` npm scripts to the nightly Web job.
- Verified Firefox and geckodriver before the browser tests. GitHub-hosted Ubuntu runner images include both; no browser installation step was added.
- Corrected the three `softprops/action-gh-release` version comments in the existing release workflow to `v3.0.4`, the upstream version tag resolving to the already pinned commit; SHA pins were not changed. This removes stale audit metadata without changing the release action used.
- Kept existing Web tests, typecheck and dependency audit; set a 20-minute browser step timeout and expanded the Web job timeout to 45 minutes.
- Updated the nightly workflow summary in `docs/CI_CD.md`.

## Security impact

No application code, dependencies, permissions, secrets or browser configuration changed. The workflow continues to use `ubuntu-latest` and existing repository-pinned actions.

## Verification

- `npm test` passed: 107 Vitest tests and 14 Node security tests; Web typecheck passed; `npm audit --audit-level=high` reported 0 vulnerabilities.
- All four Firefox browser E2E scenarios passed locally: P2P transfer and tamper rejection; media capture/encode/decode with E2EE; 8,388,645-byte input encrypted to 8,388,765 bytes over three server chunks; and chat virtualization including anchor preservation and observer cleanup.
- `actionlint`, local JSON/npm-script checks, `node --check` for each runner, and `git diff --check` passed.
- Firefox and geckodriver are present locally and documented in the GitHub-hosted Ubuntu 24.04 and 26.04 runner image manifests.

## Limitations

The hosted nightly run remains necessary to verify the scenarios on GitHub Actions runners. The chat-virtualization fixture build emits a non-fatal Vite warning that its bundled `"use client"` directive may not be preserved.
