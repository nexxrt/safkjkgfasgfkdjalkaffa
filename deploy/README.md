# HyperCord production deployment

## Design

Production images are built for `linux/amd64` and `linux/arm64`, then scanned separately for both platforms by `release.yml` only after the required CI and Security workflows pass. Images are published to the private GitHub Container Registry package `ghcr.io/nexxrt/hypercord` with a release tag and a commit tag. The server is deployed by the immutable multi-platform index digest (`ghcr.io/nexxrt/hypercord@sha256:...`), never by `latest`; Docker selects the matching platform on the production host. 32-bit ARM and other architectures are not currently supported.

The release workflow invokes a dedicated SSH forced command. A host-side `flock` lock prevents overlapping deployments. It sends the short-lived job `GITHUB_TOKEN` over SSH stdin; the server uses it to authenticate to GHCR, pulls the image, backs up the stopped `/data` volume, starts the new image, and waits for the container health check. If the new image does not become healthy, the script restores the previous image reference and restarts it. The token is not written to disk or passed in command-line arguments. The forced command accepts normal GitHub actors and the exact `[bot]` suffix used by `github-actions[bot]` on automated workflow dispatches.

This deliberately does not use Watchtower or an unauthenticated webhook listener. A container must not update merely because a mutable tag changed.

Only the HyperCord `server` image is rolled out automatically after a release. Caddy and coturn are infrastructure services: Dependabot creates reviewed PRs for their image-reference updates, but the production Compose file and those services are not silently replaced during an application release. Apply Caddy/coturn image updates as a separate reviewed infrastructure change, preserving TLS and TURN state. The one-time copied Compose file is not automatically overwritten by the deployment command.

## Required server layout

The default is `/opt/hypercord`; adjust `/etc/hypercord-deploy.conf` if the existing installation uses another path.

```text
/opt/hypercord/
  .env                         # application/runtime secrets; never in Git
  firebase-sa.json             # Firebase service account; never in Git
  deploy/
    docker-compose.yml         # copied from this repository during initial setup
    Caddyfile                  # server-specific TLS/reverse-proxy configuration
    coturn/turnserver.conf     # server-specific TURN configuration
    image.env                  # current GHCR image reference; generated, not committed
  backups/                     # offline data-volume backups, mode 0700
```

The Compose project name defaults to `deploy`, matching the existing README procedure (`cd deploy && docker compose ...`). **Before migration, inspect `docker compose ls`, the existing server container and its named volumes.** Set `HYPERCORD_COMPOSE_PROJECT` to the current project name. Changing it creates different named volumes and can make existing data appear to be missing.

The application directory, runtime secrets and Compose files remain root-owned. Keep .env mode 0600 and firebase-sa.json owner-readable only. The server process runs as UID/GID 10001. The hypercord-deploy account has a locked password, no writable home or SSH configuration, no Docker-group membership and no direct Docker socket access. Its only SSH key is root-owned and forces one exact sudo -n /usr/local/sbin/hypercord-deploy command. A sudoers rule permits only that root-owned script with no arguments and preserves only SSH_ORIGINAL_COMMAND; do not grant general sudo or add the account to docker.

Open the production firewall ports used by the stack: `80/tcp`, `443/tcp`, `3478/tcp+udp`, `5349/tcp`, and `49160-49200/udp`. Keep any existing host-specific firewall restrictions; do not expose the Docker API.

## Quick one-line server bootstrap

For a fresh Ubuntu/Debian VPS with Docker Engine + Docker Compose v2 installed:

```bash
curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-server.sh | sudo HYPERCORD_DOMAIN=hc.example.com bash
```

The installer fetches Compose/Caddy/coturn configs over HTTPS, generates a random `TURN_SECRET` into mode `0600` `.env` (preserving any existing `.env`), pulls the release image, starts the stack, and verifies `/healthz`.

### Optional read-only SSH failure counter (Tamagotchi monitor)

To show failed host SSH authentication attempts (since boot / total) in the Tamagotchi Server Monitor without giving the container root privileges, `deploy/docker-compose.yml` mounts `${SSH_HOST_LOG_DIR:-/var/log}` read-only at `/host-log:ro` and adds supplementary group `${HOST_ADM_GID:-4}` (`adm` on Ubuntu/Debian, matching `0640 root:adm` on `/var/log/auth.log`). The server automatically probes `/host-log/auth.log`, `/host-log/secure`, and `/data/ssh-failed-count.json` (an optional JSON fallback `{"since_boot": N, "total": M}` for systemd-journald-only hosts), or an explicit `SSH_AUTH_LOG_PATH`. When unmounted or unreadable, the server reports `ssh_log_available: false` and `0` safely.

### Optional embedded Go-SFU UDP / NAT tuning

For multi-user voice channels over the embedded Pion Go-SFU, the server uses `BundlePolicyMaxBundle`, IPv4 UDP/TCP transport, and dynamic coturn TURN (UDP/TCP/TLS) relay automatically. For direct single-port UDP media without TURN relay, you may optionally set `SFU_UDP_PORT` (single-port `ICEUDPMux`) or `SFU_UDP_MIN_PORT` / `SFU_UDP_MAX_PORT` and `SFU_NAT_1TO1_IP` (or `SFU_TURN_HOST` to override the TURN hostname used by the server container) in `.env`.

### TLS 1.3 PQC & strict CSP

`deploy/Caddyfile` enforces TLS 1.2–1.3 with `x25519mlkem768` post-quantum hybrid key exchange, HSTS, `Referrer-Policy`, `Permissions-Policy`, and strict `Content-Security-Policy` headers matching the Go backend.

## One-time server setup

1. Install Docker Engine, the Docker Compose v2 plugin and `flock` (provided by `util-linux`). Confirm `docker compose version` and `flock --version` work.
2. Create the deployment directory and copy the production Compose/Caddy/coturn files from the approved release. Preserve the current `.env`, `firebase-sa.json`, Docker Compose project name and named volumes.
3. Do not create image.env manually for the first deployment. The root-owned deployment script writes a pending image environment file for validation and pull, leaving the active rollback reference untouched until the offline data backup has been created and verified. Existing image.env values must be either an immutable ghcr.io/nexxrt/hypercord@sha256:<64 lowercase hex> digest or the exact local bootstrap rollback tag.
4. The first automated deployment can migrate the existing locally built server without a manual container recreation. Before stopping it, the script reads the running container immutable image config ID, creates hypercord-local:rollback-<full 64-hex image ID>, and verifies that the tag resolves to the same ID. It then stops only server, backs up and validates the existing /data volume archive, switches to the scanned GHCR digest, and health-checks the new container. If rollout fails, it restores the local image tag and restarts the previous server. Caddy, coturn, the Compose project, and the existing named volume are not recreated. Verify /healthz, login, messaging, uploads and calls after the first rollout.
5. Install the deployment command and the exact sudoers rule as root.

   Install the script and validate the sudoers file:

   ```bash
   sudo install -o root -g root -m 0755 deploy/remote-deploy.sh /usr/local/sbin/hypercord-deploy
   sudo visudo -cf deploy/hypercord-deploy.sudoers
   sudo install -o root -g root -m 0440 deploy/hypercord-deploy.sudoers /etc/sudoers.d/hypercord-deploy
   sudo visudo -cf /etc/sudoers.d/hypercord-deploy
   ```

   The sudoers rule must remain exact: no wildcard arguments, shell, editor, Docker binary or general root command. The script and optional /etc/hypercord-deploy.conf must be root-owned and not writable by hypercord-deploy. The config file is optional; defaults are /opt/hypercord, Compose project deploy and 14-day backup retention.

6. Create a dedicated ED25519 SSH key only for GitHub Actions. Disable password and keyboard-interactive SSH authentication and require public-key authentication. Keep the account password unusable: if the host's PAM/sshd refuses public-key login for a locked shadow entry, set a generated high-entropy password hash that is never retained; never assign a human-known password. Make /home/hypercord-deploy and .ssh root-owned and not writable by the account; keep shell startup files root-owned as well. On hosts where sshd reads authorized_keys with the target account's group permissions, use /home/hypercord-deploy as root:root 0755, .ssh as root:hypercord-deploy 0710, and authorized_keys as root:hypercord-deploy 0640. Verify the account can read the key but cannot write it; root:root 0700/0600 can prevent sshd from opening the file on such hosts. Install exactly one public key in the root-owned authorized_keys file using the restriction in deploy/authorized_keys.example:

   ```text
   command="/usr/bin/sudo -n /usr/local/sbin/hypercord-deploy",restrict ssh-ed25519 AAAA... hypercord-github-actions
   ```

   Do not reuse a personal SSH key. Do not add hypercord-deploy to the docker group. The Defaults:hypercord-deploy env_keep rule passes sshd original command to the root script; the forced command itself cannot be overridden by the client. Do not permit shell, PTY, agent forwarding, X11 forwarding or port forwarding. Verify that shell requests are rejected, invalid deploy commands fail before reading stdin, and a valid command reaches the script but fails safely when no ephemeral GHCR token is provided.

7. Record the server's SSH host public key out-of-band. Do not use `ssh-keyscan` as the trust source in CI. Put the verified known-hosts line into the GitHub Environment secret.

## GitHub configuration

The existing `production` Environment is restricted to `v*` tags. Keep the following four secrets in that Environment only; do not add them at repository scope. GitHub currently lists all four secret names. The manually dispatched `Production SSH smoke` workflow can validate them against a valid release tag while automatic deployment is disabled. The release workflow repeats the same no-token SSH check as a prerequisite whenever automatic deployment is enabled:

- `PRODUCTION_HOST` — DNS name or IPv4 address, without a port.
- `PRODUCTION_USER` — restricted deployment account.
- `PRODUCTION_SSH_PRIVATE_KEY` — dedicated private key corresponding to the forced-command public key; no passphrase.
- `PRODUCTION_SSH_KNOWN_HOSTS` — previously verified host key line(s), not output blindly copied from `ssh-keyscan`.

Keep the repository-level Actions variable `AUTO_DEPLOY_ENABLED` absent until the restricted SSH smoke test has passed on a valid Release Please `v*` tag and the owner explicitly authorizes the first production rollout. After a valid tag exists, run `gh workflow run production-smoke.yml --ref vX.Y.Z` (replace the ref with the exact existing release tag). The smoke test sends no GHCR token and requires the forced command to reject before creating a deployment lock, calling Docker, backing up data or changing the image. The first eligible deployment performs the one-time local-image rollback bootstrap and offline volume backup automatically. The deployment job remains skipped by default. Keep this switch at repository level because GitHub evaluates a job-level `if` before the runner declares its Environment; Environment-level variables are not available at that point.

The deployment job uses the short-lived `GITHUB_TOKEN` with `packages: read` to pull the private GHCR package. The package must grant access to this repository. No long-lived GHCR PAT is stored on the server.

## Release flow

1. A stable vMAJOR.MINOR.PATCH tag must point to a commit already merged into main and match the pending Release Please draft.
2. CI and Security must pass for the exact release commit. The server image build does not depend on Android signing or Windows packaging jobs.
3. The image is pushed to GHCR with BuildKit SBOM/provenance metadata and scanned for both supported platforms. The workflow passes the immutable digest to the production job.
4. Before enabling automatic deployment, manually run `production-smoke.yml` against an existing valid `v*` tag. It validates the release ref and runs the no-token SSH probe in the `production` Environment without publishing artifacts or changing production data.
5. If `AUTO_DEPLOY_ENABLED=true`, `release.yml` repeats the same SSH smoke test after CI/Security and before the production job; the deployment job depends on that successful result and then invokes the forced SSH command with the short-lived GHCR token after the image scan. Otherwise the image is published but the server is not touched. Android/Windows artifact publication remains a separate release result; missing Android signing material must not block a validated server rollout.



The health check currently validates the server and SQLite query path. It does not prove that external Firebase, TURN, Caddy TLS, push delivery, WebRTC or end-to-end user flows work. Perform those checks after the first migration and after infrastructure changes. The new image is staged through a separate pending env file; a failed registry pull does not alter the active image reference or stop the running service.

## Recovery

- Backups are stored in `/opt/hypercord/backups` (or the configured app directory) with mode `0700`; files older than the configured retention are pruned only after the new server passes its health check. Failed rollouts retain both the previous and current pre-deployment backups.
- Do not automatically restore a database backup merely because the previous binary failed to start. First inspect migration compatibility and application logs. Restore the data archive only under an explicit recovery procedure, with the server stopped and a second copy of the current volume preserved.
- Keep the previous image in GHCR for rollback. Do not run `docker image prune -a` as part of deployment.
- A change to the Caddyfile, coturn configuration, ports, project name or volume topology is an infrastructure change and requires separate review; this image rollout does not overwrite those server-specific files.
