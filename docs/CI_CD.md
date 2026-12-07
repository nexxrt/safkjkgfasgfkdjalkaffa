# CI/CD operations

## Workflows

| Workflow | Trigger | Purpose |
|---|---|---|
| `ci.yml` | Pull request, pushes to `main`, merge queue, manual, reusable call | Canonical version consistency, Go (+ `cmd/mcp`/`cmd/kanban-bot` build), Web, Android, .NET Windows, **Rust Linux Desktop**, server/Web E2E, unified multi-arch OCI container build/smoke/Trivy scan/ShellCheck (including one-line installers) and `CI / quality-gate` |
| `security.yml` | Pull request, pushes to `main`, merge queue, weekly schedule, manual, reusable call | Gitleaks, `govulncheck`, `npm audit --audit-level=high` (single canonical location), Trivy source+Cargo/npm/Go SBOM, CodeQL (Go, JS/TS, Kotlin compile-only, C#), targeted SARIF security gate, zizmor and actionlint |
| `nightly.yml` | Daily schedule or manual | Extended 5-minute fuzzing (`internal/totp` + `internal/mcp` `FuzzParseRPCRequest`), Firefox browser E2E scenarios (`p2p`, `media`, `file`, `chat-virtualization`, `client-flows`), and Rust Linux `cargo clippy --all-targets --locked -- -D warnings` |
| `release-management.yml` | Push to `main` or manual dispatch from `main` | Release Please Conventional Commit analysis, Release PR/version/CHANGELOG updates (including `linux/Cargo.toml` and `linux/tauri.conf.json`), exact-head CI/Security dispatch, immutable tag creation and release-workflow dispatch |
| `release.yml` | `v*` tag or explicit `workflow_dispatch` from Release management | Signed Android APK, Windows x64 executable (with optional Authenticode signing via `WINDOWS_CERT_PFX_BASE64` / `WINDOWS_CERT_PASSWORD`), **Linux Rust/Tauri x86_64 archive (`linux-latest`)**, **cross-platform `hypercord-mcp` CLI binaries**, `SHA256SUMS`, SBOM, attestations, scanned GHCR image and optional production rollout |
| `production-smoke.yml` | Manual `workflow_dispatch` against an existing `v*` tag | Validate the immutable release ref and test the restricted production SSH path without deploying or publishing artifacts |

The two required merge checks are:

- `CI / quality-gate`
- `Security / security-gate`

These are the explicit job names in the workflows; keep them unique and unchanged when configuring the ruleset.

The Web job also runs the Stage 0 architecture import guard and its negative tests after `npm ci`; existing exceptions are pinned in `scripts/architecture/legacy-imports.json` and may only shrink on subsequent PRs. See [architecture boundaries](ARCHITECTURE_BOUNDARIES.md#6-stage-0-automated-import-guard).

## Canonical version and release artifacts

The root `VERSION` file is the only product-version source. `.release-please-manifest.json` is Release Please's last-released-version cursor and must always match `VERSION`; `scripts/version.py check` enforces this. The current prepared version is `1.1.0`; it is **not a published SemVer release**. There are no stable `vMAJOR.MINOR.PATCH` tags/releases yet. The Release Please bootstrap SHA is the current pre-automation `main` commit `512136478db4daf18187bb25293fc8a4c2f95830`, so old history is not accidentally included in the first automated changelog.

Validate all mirrored metadata before changing or releasing a version:

```bash
python3 scripts/version.py check
python3 -m unittest discover -s scripts/tests -p 'test_version.py' -v
python3 -m unittest discover -s scripts/tests -p 'test_release_automation.py' -v
python3 -m unittest discover -s scripts/tests -p 'test_pr_title.py' -v
```

Normal releases do **not** require a manual version edit. Release Please analyzes merged PR titles and opens/updates one Release PR. It updates `VERSION`, `.release-please-manifest.json`, `CHANGELOG.md`, `web/package.json` and both root/package entries in `web/package-lock.json`. Android derives `versionName` and its monotonically increasing `versionCode` from `VERSION`; the version code is `MAJOR*1,000,000 + MINOR*1,000 + PATCH` (each component is limited to 0–999). .NET assembly/file metadata and OCI image labels also read or receive the canonical version. `scripts/version.py set MAJOR.MINOR.PATCH` remains an emergency/manual override and now updates the Release Please manifest as well; do not use it for routine releases or edit mirrors independently.

### Conventional Commit and SemVer policy

PR titles are validated by the required `CI / quality-gate`:

| PR title | Release effect |
|---|---|
| `feat(scope): ...` | MINOR |
| `fix(scope): ...`, `perf(scope): ...`, `revert: ...` | PATCH |
| Any release-triggering type with `!` | MAJOR |
| `[no-release] build(scope): ...`, `[no-release] docs: ...`, `[no-release] test: ...`, `[no-release] ci: ...`, `[no-release] refactor: ...`, `[no-release] chore: ...`, `[no-release] style: ...` | No version bump or release |

Release Please's default SemVer policy is `feat` → MINOR, `fix`/`perf`/`revert` → PATCH, and a breaking change → MAJOR. Maintenance-only types (`build`, `chore`, `ci`, `docs`, `refactor`, `style`, `test`) do not create a release by themselves and **must** use the explicit `[no-release] ` prefix; the prefix intentionally makes the title unparseable by Release Please while the remainder remains a Conventional Commit. The title validator rejects maintenance types without the prefix, except when the PR explicitly declares a breaking change. The prefix cannot be used to suppress `feat`, `fix`, `perf`, or `revert` releases. Runtime dependency/security fixes that affect shipped artifacts should use `fix(security): ...` or `fix(deps): ...` so they produce a PATCH release; standalone `security:` and `deps:` types are intentionally not accepted because Release Please's merge-message parser does not split those types consistently. Build-tool-only changes use `[no-release] build(deps): ...`; security maintenance that does not change shipped behavior uses `[no-release] chore(security): ...`. Breaking changes may use any allowed type with `!` (or a `BREAKING CHANGE:` footer), but cannot use `[no-release]` and must include the matching `BEGIN_COMMIT_OVERRIDE` block as described below.

The `main-protection` ruleset enforces **squash merge only**. This is intentional: Release Please recommends linear squash-merged history, and its `BEGIN_COMMIT_OVERRIDE` support applies to squash merges (not ordinary merge commits). The squash commit uses the PR title, while the override block in the PR body preserves any additional breaking-change footer. For a breaking PR, add a matching override block (the title and first override line must be identical):

```text
feat(api)!: replace the session protocol

BEGIN_COMMIT_OVERRIDE
feat(api)!: replace the session protocol
END_COMMIT_OVERRIDE
```

Alternatively, put a `BREAKING CHANGE:` footer inside the override block. The required title check validates the block and rejects a breaking title that would otherwise be silently treated as PATCH/MINOR.

The generated Release PR uses the `release-please--branches--main` branch and a Conventional Commit title. Release Please uses the `RELEASE_PLEASE_TOKEN` secret from the `release-management` Environment, which is restricted to `main`; GitHub then starts the normal `pull_request` workflows without maintainer approval. Its author may be the Release Please/GitHub Actions bot or the repository owner when `RELEASE_PLEASE_TOKEN` is the owner's PAT; the workflow accepts only those identities on that exact branch. Prefer a GitHub App installation token or fine-grained token with only the repository permissions needed to write contents, pull requests and issues. The management workflow also dispatches `ci.yml` and `security.yml` against that exact branch head on every run with an open Release PR, including retries for an unchanged head SHA. **GitHub does not evaluate job checks from `workflow_dispatch` runs as pull-request required checks**, even when those runs test the exact PR head SHA. Therefore, after dispatching, Release Management verifies each newly created run by its run ID, workflow, event, branch, exact head SHA, overall conclusion and aggregate job. It publishes `CI / quality-gate` and `Security / security-gate` as commit statuses on that exact SHA using the scoped `GITHUB_TOKEN` with `statuses: write`; both are set to pending before dispatch; after both runs complete, each context is set to success or failure according to its own verified aggregate result. The status API response is checked for the exact context, state, target URL and `github-actions[bot]` creator (the response does not contain a SHA field; the request path pins it). The `main-protection` ruleset continues to require the same two contexts from the GitHub Actions integration. Run IDs are compared against a pre-dispatch high-water mark so a previous successful run for the same commit cannot be mistaken for the current dispatch. After the Release PR is merged, Release Please creates a draft GitHub Release and the matching `vX.Y.Z` tag. The management workflow explicitly dispatches `release.yml` on that tag and waits for the newly created run, again using a run-ID high-water mark.

The prepared `1.1.0` remains a baseline, not an automatic initial release. The first automated release will include only releasable changes merged after the bootstrap SHA; a `fix`, `perf`, or `revert` produces `1.1.1`, a `feat` produces `1.2.0`, and a breaking change produces `2.0.0`. Build-only maintenance does not bump the version; shipped dependency fixes use `fix(deps): ...` and therefore produce PATCH.

A release tag must be exactly `v$(cat VERSION)`. The release validator rejects mismatched tags, tags not on `main`, and tags without the expected Release Please draft. A successful versioned release publishes:

- `HyperCord-android.apk` — signed Android WebView + Push application (`android-latest`).
- `HyperCord-win-x64.exe` — .NET 10 / WebView2 desktop wrapper (`windows-latest`; automatically Authenticode-signed when `WINDOWS_CERT_PFX_BASE64` and `WINDOWS_CERT_PASSWORD` secrets are configured).
- `HyperCord-linux-x86_64.tar.gz` — Rust / Tauri v2 / WebKitGTK Linux desktop client (`linux-latest`).
- `hypercord-mcp-{linux-amd64,linux-arm64,windows-amd64.exe,darwin-arm64}` — cross-platform Zero-Knowledge E2EE MCP CLI binaries.
- SHA-256 checksums (`SHA256SUMS` + per-client `.sha256`), CycloneDX SBOM and provenance attestations where GitHub supports them.
- A multi-platform GHCR image tagged by release and commit, with its immutable digest scanned for both `linux/amd64` and `linux/arm64`.


There are deliberately no workflow path filters. A required check must not remain pending merely because a changed path caused a workflow to be skipped.
Workflow permissions are empty by default. Only the release-management job receives `actions: write`, `contents: write`, `issues: write`, `pull-requests: write` and `statuses: write` to manage Release Please PRs, labels, explicit workflow dispatches and the verified commit-status bridge. The release publication job alone receives `contents: write`, `attestations: write` and `id-token: write`; the container job receives `packages: write`. Android signing secrets belong only in the `android-signing` Environment.

**Repository settings (verified 2026-11-30):** the owner applied and the GitHub API confirmed the active `main-protection` and `immutable-version-tags` rulesets, Actions PR-creation permission, read-only default `GITHUB_TOKEN` permissions and full-length SHA-pinning enforcement. The `android-signing`, `release` and `production` Environments remain restricted to `v*` tags; a separate `release-management` Environment is restricted to `main` and contains the `RELEASE_PLEASE_TOKEN` secret. See [`GITHUB_FREE_GOVERNANCE.md`](GITHUB_FREE_GOVERNANCE.md) for details.

The repository is public; GitHub Free supports these controls for public repositories. The GHCR image namespace is `ghcr.io/nexxrt/hypercord`, matching the repository owner and its repository-scoped `GITHUB_TOKEN`; the Dockerfile source label links the package to this repository. The four Android signing secrets in the `android-signing` Environment are required for a signed Android artifact and the complete client release, but they do not gate server-image publication or production deployment. `RELEASE_PLEASE_TOKEN` is stored only in the `release-management` Environment and is used only by the pinned Release Please action. The `production` Environment now lists all four required SSH secret names; their values are not stored in the repository or documentation. The manual `production-smoke.yml` workflow verifies the key fingerprint, pinned host key, forced command and restricted sudo path on a valid `v*` tag with an empty stdin, expecting rejection before any deployment operation. When automatic deployment is enabled, `release.yml` repeats the same check and makes deployment depend on its success. `AUTO_DEPLOY_ENABLED` remains absent, so no automatic production rollout is possible. The first authorized deployment automatically pins the running local image as a rollback target and verifies an offline data-volume backup before replacing only the server container.

## Local verification commands

### Repository metadata

The executable modes of `android/gradlew` and `deploy/remote-deploy.sh` are part of the CI contract. Verify the Git index and checkout before running the component jobs:

```bash
python3 -m unittest discover -s scripts/tests -p 'test_repository_file_modes.py' -v
```

### Go server

```bash
cd server
gofmt -l .
go vet ./...
go test -race -coverprofile=coverage.out ./cmd/... ./internal/...
go test -race ./e2e
govulncheck ./...
```

The repository pins Go `1.26.11` through `go.mod`'s `toolchain` directive.

### Web client

```bash
cd web
npm ci
npm audit --audit-level=high
npm run typecheck
npm test
npm run build
```

The static export is written to `web/out`. The server E2E workflow replaces the checked-in copy with the export produced in that same CI run.

### Android client

```bash
cd android
./gradlew --dependency-verification=strict \
  :app:lintDebug :app:testDebugUnitTest :app:assembleDebug --no-daemon
```

The Gradle 9.9.2 Wrapper and Android Gradle Plugin 9.5.3 are committed. AGP 9 provides built-in Kotlin, so the project does not apply a second `org.jetbrains.kotlin.android` plugin. Strict dependency verification remains enabled. The scanned, build-only `androidLintTool` configuration locks Guava at patched `33.7.2-jre` and Bouncy Castle (`bcprov`, `bcpkix`, `bcutil`) at `1.85`; these dependencies are part of the build supply chain even though they are not packaged into the APK. All 233 newly introduced SHA-256 verification records were independently checked against repository sidecars: 103 Google Maven SHA-256 sidecars, 38 Maven Central SHA-256 sidecars, and 92 Maven Central SHA-1 sidecars followed by SHA-256 rehashing (including `failureaccess:1.0.3`, for which SHA-256 sidecars are not published). Debug APKs are CI test artifacts only; they are not published as production releases. `kotlin-stdlib-common` also has manually maintained runtime lock entries: AGP 9.5 navigation resource processing resolves it from runtime variants even though Gradle's dependency report exposes it only as a constraint. `scripts/tests/test_android_dependency_lock.py` guards these entries and runs in the required CI metadata job; the Security workflow runs the complete Python test suite. AndroidX Dependabot updates must refresh both `gradle.lockfile` and `verification-metadata.xml`, without removing those runtime entries.

### Windows desktop wrapper

```powershell
dotnet restore windows/HyperCord.csproj -r win-x64 --locked-mode
dotnet restore windows/HyperCord.Tests/HyperCord.Tests.csproj --locked-mode
dotnet test windows/HyperCord.Tests/HyperCord.Tests.csproj --configuration Release --no-restore
dotnet publish windows/HyperCord.csproj --configuration Release --runtime win-x64 --self-contained true --no-restore -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true
```

The desktop wrapper targets .NET 10 LTS. The test project compiles the same URL policy source as the application and can run cross-platform. Both Windows and Android WebView wrappers use exact-origin HTTPS allowlists; unsafe schemes and userinfo are rejected.

### Linux desktop client (Rust / Tauri v2)

```bash
cd linux
cargo test --locked
cargo build --release --features tauri-gui --locked
```

On Ubuntu/Debian hosts, install `libwebkit2gtk-4.1-dev libappindicator3-dev librsvg2-dev patchelf` before compiling `--features tauri-gui`. `linux/src/url_policy.rs` enforces the same structural HTTPS origin, `about:blank`/`blob:` navigation, external URL, and `SHA256SUMS` checks as Windows and Android.

### Containers

```bash
cp .env.example .env
cp deploy/image.env.example deploy/image.env
docker compose --env-file .env --env-file deploy/image.env -p deploy --project-directory deploy -f deploy/docker-compose.yml config --quiet
rm -f .env deploy/image.env
docker run --rm -v "$PWD:/mnt:ro" \
  koalaman/shellcheck@sha256:2097951f02e735b613f4a34de20c40f937a6c8f18ecb170612c88c34517221fb \
  /mnt/deploy/remote-deploy.sh /mnt/deploy/tests/remote-deploy.test.sh
bash -n deploy/remote-deploy.sh deploy/tests/remote-deploy.test.sh
bash deploy/tests/remote-deploy.test.sh
docker build --pull -t hypercord:ci .
```

Do not use production secrets in local CI validation. The workflow uses `.env.example` and `deploy/image.env.example` only to validate Compose interpolation. The deployment rollback script is checked with digest-pinned ShellCheck, Bash syntax validation and fake-Docker success/rollback tests; the real server rollout is not run from CI. The production server runs as UID 10001 with a read-only root filesystem, all Linux capabilities dropped, no-new-privileges, and a bounded 128 MiB noexec/nosuid /tmp tmpfs for multipart upload spill files.
The multi-platform Dockerfile keeps the Node static-export and Go toolchain stages on `$BUILDPLATFORM`; Go binaries are cross-compiled using BuildKit's `TARGETOS` and `TARGETARCH`. This avoids running the CPU-heavy Node/Go build steps under ARM64 QEMU. The OCI verifier checks both manifest platforms and the ELF machine IDs of `hypercord-server` and `hypercord-mcp` in every required image, not just the index labels.

## GitHub repository settings

The following repository settings were applied and verified through the GitHub API on 2026-11-29:

- Active `main-protection` ruleset on `main`: PR required, squash-only merging, zero required approvals and no required reviewers, stale approvals dismissed if present, conversation resolution required, `CI / quality-gate` and `Security / security-gate` required specifically from GitHub Actions integration `15368`, branches must be up to date, force-push and deletion blocked, no bypass actors.
- Active `immutable-version-tags` ruleset on `v*`: creation allowed; updates and deletion blocked; no bypass actors.
- Actions may create and approve PRs. Default `GITHUB_TOKEN` permissions remain read-only; individual jobs request only their declared permissions.
- Full-length 40-character SHA pinning is enforced at repository level. Current workflow references are SHA-pinned and checked by actionlint.
- `android-signing`, `release` and `production` Environments exist and each allows only `v*` tag deployments.
- `AUTO_DEPLOY_ENABLED` is absent, so production deployment remains disabled.
- Production SSH secrets belong only in the production Environment. The deployment account is restricted to a root-owned script via an exact passwordless sudoers rule with no arguments; it is not a member of the Docker group.

The repository is public and the settings are supported on GitHub Free. The `production` Environment contains the four required SSH secret names (`PRODUCTION_HOST`, `PRODUCTION_USER`, `PRODUCTION_SSH_PRIVATE_KEY`, `PRODUCTION_SSH_KNOWN_HOSTS`); their values are validated by the manually dispatched tag-scoped smoke workflow and, if auto-deploy is enabled, again by the release deployment preflight. `AUTO_DEPLOY_ENABLED` remains absent. Do not weaken or bypass these controls to make a release pass.

## Android signing secrets

The `android-signing` Environment currently has no secrets, so a signed Android release will fail closed until these Environment secrets are configured. `RELEASE_PLEASE_TOKEN` is stored separately in the `release-management` Environment:

- `ANDROID_KEYSTORE_BASE64` — base64-encoded JKS/PKCS12 keystore.
- `ANDROID_KEYSTORE_PASSWORD` — keystore password.
- `ANDROID_KEY_ALIAS` — signing key alias.
- `ANDROID_KEY_PASSWORD` — signing key password.

Use the existing production signing key if the app has ever been distributed. Do not replace an existing signing identity. If no production key exists and no signed build has been distributed, create one once, preserve a secure offline backup, and add the four values only to the `android-signing` Environment. Example encoding on Linux:

```bash
base64 -w0 release.jks
```

The `release` Environment requires no secrets. The `production` Environment remains intentionally empty until the server migration and restricted SSH deployment are ready. Do not add signing or production secrets at repository scope.

## Release procedure

1. Squash-merge ordinary feature/fix PRs only after `CI / quality-gate` and `Security / security-gate` pass. The main ruleset rejects merge commits and rebase merges. Titles must follow the Conventional Commit policy above.
2. On every push to `main`, `release-management.yml` runs Release Please. If there are no releasable changes, it does nothing. Otherwise it creates or updates the single Release PR, including the calculated SemVer bump and generated changelog.
3. The management workflow validates the generated PR title, dispatches CI and Security on the exact Release PR head SHA, waits for both workflows, and verifies both aggregate check runs on that SHA. Merge the Release PR only after those checks succeed.
4. Merging the Release PR causes Release Please to create a draft GitHub Release and the matching immutable-by-policy `vX.Y.Z` tag. The management workflow explicitly dispatches `release.yml` against that tag because the tag was created with `GITHUB_TOKEN` and therefore does not trigger a normal `push` workflow.
5. `release.yml` re-runs CI and Security, builds the signed Android APK and Windows WebView2 executable, and builds a uniquely named GHCR candidate image. Trivy scans both `linux/amd64` and `linux/arm64` from the candidate's immutable digest. Only after both scans pass does Buildx promote that exact digest to the version and commit tags; the workflow verifies each promoted tag resolves to the scanned digest.
6. The client-artifact publish job separately requires the signed Android APK and Windows WebView2 executable, then generates checksums, CycloneDX SBOM and provenance attestations and publishes the versioned GitHub Release. Production deployment is independent of that client-artifact job and uses only the validated immutable server image digest. Missing Android signing material can leave client publication failed while still allowing a successful server deployment; the overall release workflow will remain failed until the client-release prerequisite is resolved.
7. If a release run fails while the versioned release is still a draft, fix the cause and rerun `release.yml` on the existing tag; do not delete, move or recreate the tag. Example: `gh workflow run release.yml --ref v1.1.1`. The management workflow waits for the complete release run before it processes another `main` update.
8. If `AUTO_DEPLOY_ENABLED` is not `true`, the image and artifacts are published but production is not touched. If enabled, the workflow uses the restricted SSH deployment command and immutable digest.

The release workflow deliberately refuses tags without a Release Please draft. Do not manually tag `main` or edit version mirrors to force a release. For a deliberate version override, update the canonical version and Release Please manifest together in a reviewed PR, then verify the release configuration and CI before merging.

The Windows WebView2 executable is currently not Authenticode-signed. Its SHA-256 checksum and source provenance improve traceability but do not replace publisher code signing. Configure a trusted Windows code-signing certificate before broad distribution if SmartScreen reputation and publisher identity are required.

Only the HyperCord server image is automatically rolled out on release. Caddy and coturn updates arrive as reviewed Dependabot PRs and require a separate infrastructure deployment; they are not restarted by the application rollout. The one-time production bootstrap and restricted SSH deployment command are documented in deploy/README.md. The deployment script generates deploy/image.env from the immutable GHCR index digest; it never uses mutable release tags. On the first rollout it creates and verifies a local rollback tag from the running container image ID, then stops only the server, validates an offline backup of the existing data volume, and replaces the server with the scanned GHCR digest. A pending env file is used for config validation and image pull so registry failures leave the active rollback reference and running service unchanged. The production job is disabled unless the repository-level Actions variable `AUTO_DEPLOY_ENABLED=true` is set under Settings → Secrets and variables → Actions → Variables. It remains absent. Do not set this switch only at Environment level: the job-level `if` is evaluated before the runner declares its Environment. Keep deployment credentials in the `production` Environment. The manual `production-smoke.yml` workflow can run the no-token SSH smoke test on a validated `v*` tag while deployment is disabled. If auto-deploy is later enabled, `release.yml` repeats the test and makes the actual deployment job depend on its success. No manual local-image container recreation is required. The SSH key is forced to /usr/bin/sudo -n /usr/local/sbin/hypercord-deploy; the sudoers rule allows only that root-owned script with no arguments and preserves SSH_ORIGINAL_COMMAND. The deployment account remains outside the Docker group.


## Local Trivy verification

The Trivy CLI image is pinned by digest to `aquasec/trivy@sha256:8f6bb947dbc528902e11f2f5be52f7b519f6a39d5d148f41166f2040499768fb` (0.76.2). The source scan includes development dependencies:

```bash
TRIVY_IMAGE='aquasec/trivy@sha256:8f6bb947dbc528902e11f2f5be52f7b519f6a39d5d148f41166f2040499768fb'
docker run --rm -v "$PWD:/work" -v "$HOME/.cache/trivy:/root/.cache" -w /work \
  "$TRIVY_IMAGE" fs --include-dev-deps --scanners vuln,misconfig \
  --pkg-types os,library --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 /work
```

For image scans, mount `/var/run/docker.sock` and pass the local image reference to `trivy image`.

## Known compatibility follow-up

The Android build currently retains Firebase's legacy registration-token flow because the server contract stores `fcm_token` and sends FCM HTTP v1 messages using the `token` target. Firebase has deprecated the legacy token APIs in favor of Firebase Installation IDs; changing the Android client alone would break push delivery. Track the coordinated Android/WebView/API/database/server migration in `CI_CD_REMEDIATION_PLAN.md` before the legacy API is removed.

## Security scanning behavior

- Gitleaks scans both the current source tree and Git history. `.gitleaks-baseline.json` contains only redacted, reviewed pre-existing findings. New findings are not automatically accepted.
- Dependabot tracks GitHub Actions, Go, npm, Gradle, NuGet, the root Dockerfile and Docker Compose (`/deploy`). The root Dockerfile and Caddy/Coturn production images are pinned by verified OCI index digests; Dependabot opens reviewable digest-update PRs. Version updates have a seven-day cooldown; GitHub security updates bypass this cooldown.
- `.gitleaks.toml` allows the public Firebase client API key only in `android/app/google-services.json`; restrict that key in Google Cloud to the expected app and APIs.
- The hard-coded Giphy key was removed from current source. It remains in historical commits and must be revoked/rotated at Giphy; rewriting shared Git history is intentionally not part of this change.
- `govulncheck` uses Go call reachability; Trivy additionally checks dependency and configuration manifests, including Android build-tool and test dependencies.
- CodeQL writes SARIF files as workflow artifacts, so scanning does not depend on a GitHub Advanced Security license. `scripts/check_sarif_security.py` parses all language SARIF and blocks findings with `security-severity >= 7.0`; the gate itself is unit-tested. Zizmor runs from a hash-locked PyPI wheel and blocks medium-or-higher, high-confidence findings; actionlint and the dependency/security jobs are also blocking checks.
- Trivy 0.76.2 is pinned by container-image digest. Source scans include development dependencies; image scans cover OS and application libraries. The scanner ignores vulnerabilities without a published fix and blocks on fixed High/Critical findings. Review any ignored/unfixed findings during scheduled maintenance.

## Changelog and plan

- Detailed change record: [`changelogs/2026-11-27-ci-cd-hardening.md`](../changelogs/2026-11-27-ci-cd-hardening.md)
- Remediation checklist: [`CI_CD_REMEDIATION_PLAN.md`](CI_CD_REMEDIATION_PLAN.md)

### Feature-branch push validation

Pull-request events are the canonical CI/Security trigger for feature branches; pushes to `main` continue to run both workflows. Feature-branch push triggers are intentionally disabled because an open PR already runs the same workflows. Running both events duplicated every expensive Android/CodeQL/OCI job, produced duplicate check-run names, and increased dependency-registry rate limiting. Open a PR early to get the full validation; do not rely on a standalone feature-branch push for checks.
