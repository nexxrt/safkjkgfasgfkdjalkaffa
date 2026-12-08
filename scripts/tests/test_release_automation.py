import json
import re
import unittest
from pathlib import Path

from scripts.version import read_version

ROOT = Path(__file__).resolve().parents[2]


class ReleaseAutomationConfigTests(unittest.TestCase):
    def setUp(self):
        self.config = json.loads((ROOT / 'release-please-config.json').read_text(encoding='utf-8'))
        self.manifest = json.loads((ROOT / '.release-please-manifest.json').read_text(encoding='utf-8'))

    def test_release_please_manifest_tracks_the_canonical_product_version(self):
        self.assertEqual(self.manifest, {'.': read_version(ROOT)})

    def test_release_please_bootstrap_is_a_full_git_sha(self):
        self.assertRegex(self.config['bootstrap-sha'], re.compile(r'^[0-9a-f]{40}$'))

    def test_release_please_updates_every_product_version_mirror(self):
        package = self.config['packages']['.']
        self.assertEqual(self.config['release-type'], 'simple')
        self.assertEqual(package['release-type'], 'simple')
        self.assertEqual(package['version-file'], 'VERSION')
        self.assertEqual(
            {(entry['path'], entry['jsonpath']) for entry in package['extra-files'] if entry['type'] == 'json'},
            {
                ('web/package.json', '$.version'),
                ('web/package-lock.json', '$.version'),
                ('web/package-lock.json', "$.packages[''].version"),
                ('linux/tauri.conf.json', '$.version'),
            },
        )
        self.assertEqual(
            [entry for entry in package['extra-files'] if entry['type'] != 'json'],
            [{'type': 'generic', 'path': 'server/internal/modules/product_version.go'}],
        )
        self.assertTrue(self.config['draft'])
        self.assertTrue(self.config['force-tag-creation'])
        self.assertTrue(self.config['include-v-in-tag'])
        self.assertFalse(self.config['include-component-in-tag'])

    def test_release_automation_uses_pinned_action_and_explicit_workflow_dispatch(self):
        workflow = (ROOT / '.github/workflows/release-management.yml').read_text(encoding='utf-8')
        self.assertRegex(
            workflow,
            r'googleapis/release-please-action@45996ed1f6d02564a971a2fa1b5860e934307cf7',
        )
        for required in (
            'branches: [main]',
            'workflow_dispatch:',
            'actions: write',
            'contents: write',
            'pull-requests: write',
            'gh workflow run ci.yml',
            'gh workflow run security.yml',
            'gh workflow run release.yml',
            '--ref main -f release_tag="$RELEASE_TAG"',
            'gh run watch',
            'local baseline="$2"',
            'databaseId > $baseline',
            "author_is_bot=\"$(jq -r '.author.is_bot' <<<\"$pr_json\")\"",
            "app/github-actions",
            "github-actions[bot]",
        ):
            with self.subTest(required=required):
                self.assertIn(required, workflow)


    def test_release_manager_bridges_exact_dispatch_runs_to_required_commit_statuses(self):
        workflow = (ROOT / '.github/workflows/release-management.yml').read_text(encoding='utf-8')
        publisher = (ROOT / 'scripts/publish_release_statuses.py').read_text(encoding='utf-8')
        step = workflow.split('      - name: Run CI and Security and report required Release PR statuses\n', 1)[1]

        self.assertIn('statuses: write', workflow)
        self.assertIn('python3 scripts/publish_release_statuses.py', step)
        self.assertIn('--state pending', step)
        self.assertIn('--state finalize', step)
        self.assertLess(step.index('--state pending'), step.index('gh workflow run ci.yml'))
        self.assertLess(step.index('ci_run_id="$(wait_for_workflow ci.yml'), step.index('--state finalize'))
        self.assertIn('gh run watch "$run_id" --interval 10 >&2', step)
        self.assertIn('workflow_dispatch', publisher)
        self.assertIn('headSha', publisher)
        self.assertIn('headBranch', publisher)
        self.assertIn('workflowName', publisher)
        self.assertIn('CI / quality-gate', publisher)
        self.assertIn('Security / security-gate', publisher)
        self.assertIn('repos/{repo}/statuses/{sha}', publisher)
        self.assertIn('github-actions[bot]', publisher)
        self.assertIn('target_url', publisher)

    def test_release_please_bot_identity_is_consistent_across_manager_and_ci(self):
        manager = (ROOT / '.github/workflows/release-management.yml').read_text(encoding='utf-8')
        ci = (ROOT / '.github/workflows/ci.yml').read_text(encoding='utf-8')

        self.assertIn(".author.is_bot", manager)
        self.assertIn("'app/github-actions'", manager)
        self.assertIn("'github-actions[bot]'", manager)
        self.assertIn("github.event.pull_request.user.login == 'app/github-actions'", ci)
        self.assertIn("github.event.pull_request.user.login == 'github-actions[bot]'", ci)

    def test_private_ghcr_scan_receives_isolated_read_only_docker_credentials(self):
        workflow = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        self.assertIn('DOCKER_CONFIG: ${{ github.workspace }}/../hypercord-docker-config', workflow)
        self.assertIn('install -d -m 700 "$DOCKER_CONFIG"', workflow)
        self.assertIn('chmod 600 "$DOCKER_CONFIG/config.json"', workflow)
        container_job = workflow.split('  container-publish:\n', 1)[1]
        prepare_index = container_job.index('      - name: Prepare isolated Docker credentials directory\n')
        qemu_index = container_job.index('      - name: Set up QEMU for ARM64 image builds\n')
        self.assertLess(prepare_index, qemu_index)
        scan_step = container_job.split('      - name: Scan both published image platforms by immutable digest\n', 1)[1].split('\n      - name:', 1)[0]
        self.assertIn('-v "$DOCKER_CONFIG:/root/.docker:ro"', scan_step)
        self.assertNotIn('-v "$HOME/.docker:/root/.docker:ro"', workflow)
        self.assertIn('rm -rf "$DOCKER_CONFIG"', workflow)

    def test_container_image_namespace_matches_personal_repository_owner(self):
        workflow = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        deploy = (ROOT / 'deploy/remote-deploy.sh').read_text(encoding='utf-8')
        image_env = (ROOT / 'deploy/image.env.example').read_text(encoding='utf-8')
        dockerfile = (ROOT / 'Dockerfile').read_text(encoding='utf-8')
        self.assertIn('IMAGE: ghcr.io/nexxrt/hypercord', workflow)
        self.assertIn("readonly IMAGE_NAME='ghcr.io/nexxrt/hypercord'", deploy)
        self.assertIn('HYPERCORD_IMAGE=ghcr.io/nexxrt/hypercord@sha256:', image_env)
        self.assertIn('org.opencontainers.image.source=\"https://github.com/nexxrt/safkjkgfasgfkdjalkaffa\"', dockerfile)

    def test_server_image_publish_and_deploy_do_not_depend_on_client_signing(self):
        workflow = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        container_job = workflow.split('  container-publish:', 1)[1].split('  publish:', 1)[0]
        deploy_job = workflow.split('  deploy-production:', 1)[1]
        container_needs = next(line.strip() for line in container_job.splitlines() if line.strip().startswith('needs:'))
        deploy_needs = next(line.strip() for line in deploy_job.splitlines() if line.strip().startswith('needs:'))
        self.assertEqual(container_needs, 'needs: [validate-tag, ci, security]')
        self.assertEqual(deploy_needs, 'needs: [validate-tag, ci, security, container-publish, production-ssh-smoke]')

    def test_deployment_ssh_uses_exact_root_owned_sudo_command(self):
        authorized_keys = (ROOT / 'deploy/authorized_keys.example').read_text(encoding='utf-8')
        sudoers = (ROOT / 'deploy/hypercord-deploy.sudoers').read_text(encoding='utf-8')
        self.assertIn('command="/usr/bin/sudo -n /usr/local/sbin/hypercord-deploy",restrict', authorized_keys)
        self.assertIn('Defaults:hypercord-deploy env_keep += "SSH_ORIGINAL_COMMAND"', sudoers)
        self.assertIn('hypercord-deploy ALL=(root) NOPASSWD: /usr/local/sbin/hypercord-deploy ""', sudoers)
        self.assertNotIn('docker', sudoers.lower())

    def test_release_workflow_requires_versioned_tag_and_scans_before_promotion(self):
        workflow = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        self.assertIn('workflow_dispatch:', workflow)
        self.assertIn('release_tag:', workflow)
        self.assertIn('Release workflows must be dispatched from main', workflow)
        self.assertIn('environment: release-management', workflow)
        build = workflow.index('candidate-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT')
        scan = workflow.index('Scan both published image platforms by immutable digest')
        promote = workflow.index('Promote scanned digest to version and commit tags')
        self.assertLess(build, scan)
        self.assertLess(scan, promote)
        self.assertIn('Refusing to overwrite immutable tag', workflow)
        self.assertIn('Preflight every target before writing any tag', workflow)
        self.assertIn('Require the Release Please draft release', workflow)
        self.assertIn('cache-disabled: true', workflow)
        self.assertIn('release(tagName:$tag){description}', workflow)

    def test_feature_branch_checks_are_pr_canonical_not_duplicated_on_push(self):
        for filename in ('.github/workflows/ci.yml', '.github/workflows/security.yml'):
            workflow = (ROOT / filename).read_text(encoding='utf-8')
            self.assertRegex(workflow, r'(?m)^  push:\n    branches: \[main\]$')
            self.assertNotIn("'feature/**'", workflow)

    def test_production_ssh_smoke_is_tag_scoped_and_uses_only_a_no_token_probe(self):
        release = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        smoke_job = release.split('  production-ssh-smoke:\n', 1)[1].split('\n  deploy-production:', 1)[0]
        ci_workflow = (ROOT / '.github/workflows/ci.yml').read_text(encoding='utf-8')
        manual = (ROOT / '.github/workflows/production-smoke.yml').read_text(encoding='utf-8')
        action = (ROOT / '.github/actions/production-ssh-smoke/action.yml').read_text(encoding='utf-8')
        smoke_script = (ROOT / 'deploy/production-ssh-smoke.sh').read_text(encoding='utf-8')

        self.assertNotIn('production-ssh-smoke:', ci_workflow)
        self.assertIn("if: ${{ vars.AUTO_DEPLOY_ENABLED == 'true' }}", smoke_job)
        self.assertIn('needs: [validate-tag, ci, security]', smoke_job)
        self.assertIn('name: production', smoke_job)
        self.assertIn('uses: ./.github/actions/production-ssh-smoke', smoke_job)

        self.assertIn('workflow_dispatch:', manual)
        self.assertIn('[[ "$GITHUB_REF_TYPE" == tag && "$GITHUB_REF" == refs/tags/v* ]]', manual)
        self.assertIn('git merge-base --is-ancestor "$GITHUB_SHA" origin/main', manual)
        self.assertIn('environment:\n      name: production', manual)
        self.assertIn('uses: ./.github/actions/production-ssh-smoke', manual)

        self.assertIn('PRODUCTION_HOST: ${{ inputs.production-host }}', action)
        self.assertIn('PRODUCTION_USER: ${{ inputs.production-user }}', action)
        self.assertIn('PRODUCTION_SSH_PRIVATE_KEY: ${{ inputs.ssh-private-key }}', action)
        self.assertIn('PRODUCTION_SSH_KNOWN_HOSTS: ${{ inputs.ssh-known-hosts }}', action)
        self.assertIn('run: bash deploy/production-ssh-smoke.sh', action)
        self.assertIn('ssh-keygen -F "$PRODUCTION_HOST" -f "$ssh_dir/known_hosts"', smoke_script)
        self.assertIn('SHA256:qoM57uPukHaYEUDu7aevwhsT8htPK2T1QH8bKzZseoY', smoke_script)
        self.assertIn('"deploy $GITHUB_ACTOR sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"', smoke_script)
        self.assertIn('</dev/null 2>&1)', smoke_script)
        self.assertIn('[[ "$status" -ne 1 ]]', smoke_script)
        self.assertIn('Missing ephemeral GHCR read token on stdin.', smoke_script)
        self.assertNotIn('GHCR_TOKEN', smoke_script)
        self.assertNotRegex(smoke_script, r'\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b')

    def test_release_image_promotion_e2e_is_required_in_multiarch_ci(self):
        workflow = (ROOT / '.github/workflows/ci.yml').read_text(encoding='utf-8')
        script = ROOT / 'scripts/tests/e2e/release-image-promotion.sh'
        self.assertTrue(script.is_file())
        self.assertTrue(script.stat().st_mode & 0o111)
        self.assertIn('bash scripts/tests/e2e/release-image-promotion.sh', workflow)
        e2e = script.read_text(encoding='utf-8')
        for required in (
            'Build and publish immutable release image',
            'Promote scanned digest to version and commit tags',
            'candidate-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT',
            'Refusing to overwrite immutable tag',
            'Promotion partially created the version tag',
            'registry@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373',
        ):
            with self.subTest(required=required):
                self.assertIn(required, e2e)


if __name__ == '__main__':
    unittest.main()
