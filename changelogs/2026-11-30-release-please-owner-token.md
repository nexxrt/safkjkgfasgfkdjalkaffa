# Release Please owner-token compatibility

## Reason

The repository uses an owner PAT for `RELEASE_PLEASE_TOKEN`. Release Please therefore created its release PR under the repository owner's account, while the release-management workflow and CI title check only accepted bot accounts. That prevented the automated release pipeline from validating its own release PR.

## Changes

- Accept the repository owner as a trusted Release Please PR author only on `release-please--branches--main`.
- Validate the generated Conventional Commit release title for that owner-authored PR.
- Document the supported bot and owner-token identities in the CI/CD guide.

## Security impact

The identity exception is restricted to the dedicated Release Please branch. The workflow still validates the branch name, immutable head SHA and release title before dispatching release checks.

## Verification

- Confirmed the current Release Please PR is authored by the repository owner because the configured credential is a PAT.
- Confirmed `scripts/check_pr_title.py --allow-release-title` accepts `chore(main): release 1.2.0`.
- GitHub Actions validation is required on the follow-up PR before merge.

## Remaining actions

- Merge this correction after required CI and Security checks pass; the main-branch release manager will then retry the open Release PR automatically.
- Merge the generated Release PR after its required statuses pass to start the versioned release and deployment workflow.
