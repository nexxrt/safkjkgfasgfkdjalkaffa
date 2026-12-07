# Stage 0 — architecture boundaries ledger

Base: `7f374d419cd189dd8a7d368436ce1cfb3531c007` (v2.3.0).

Owner request: classify all Core and optional features, freeze eight architectural invariants, ensure official modules are separately packaged in the target, deliver a verified PR. Scope: normative architecture specification, truthful current-state inventory, import regression guard, CI integration, tests and PR. Out of scope: implementation extraction, new runtime/SDK versions, crypto changes, storage migrations, feature additions, production deployment and main merge.

Acceptance:
- [x] Inventory ownership and observed coupling at the current main SHA.
- [x] Record all eight invariants and objective runtime/build acceptance criteria.
- [x] Preserve current APIs and feature behavior; explicitly distinguish target from implementation.
- [x] Add source-based guard with exact baseline and negative tests; wire it to existing required CI gate.
- [x] Local guard tests and workflow lint pass.
- [x] Verify local product checks: locked Web install, typecheck, 228 Vitest tests (52 files), 18 Node security tests, production build; Go 1.26.11 vet and fresh `go test -race -count=1 ./...` (16 packages including `server/e2e`); version metadata and actionlint pass. Initial shared Go cache permission failure resolved with an isolated module cache.
- [ ] Publish branch and PR; verify remote checks on exact head.

Next migration: design the versioned broker/runtime contract, then extract official packages incrementally with compatibility tests. Do not mark B01–B08 complete until their explicit acceptance criteria pass.
