# Signed widget presentation prototype

This is an experimental data-only package envelope, not an approved public
SDK, archive format, publisher registry, or production install mechanism.

The envelope is the exact compact ECMAScript JSON serialization, in order, of
`{format, manifest, presentation, signature}`. The format is
`hypercord.widget-package.prototype/1`. The two content fields are strings:
the exact compact normalized local client manifest and the exact pretty JSON
(prototype/2, two-space indentation and one final newline) produced by the
presentation builder. The signature is lowercase hexadecimal Ed25519 over
UTF-8 of `JSON.stringify([format, manifest, presentation])`.

The offline Node helper `signWidgetPackage(manifest, presentation, privateKey)`
accepts an Ed25519 private KeyObject. It does not normalize or validate the
input manifest, distribute keys, or grant trust. The trusted host supplies
the pinned raw 32-byte public key independently, as lowercase hex. The
verifier checks the signature with strict Ed25519 verification, exact
serialization, normalized manifest and bounded presentation; it rejects
duplicate/extra envelope fields, alternate encodings and invalid content.
Limits: 512 KiB envelope, 128 KiB per content string. There are no archive
entries, executable entrypoints or remote URLs in this envelope.

The experimental verified Runtime entrypoint requires a separately installed,
active, account-owned local widget with an exact matching stored manifest.
The owner policy receives the key fingerprint, manifest, presentation and
envelope digests and must independently approve each exact request. It must
signal trust/policy changes for immediate reactive revocation. A valid
signature alone confers no permission.

The original raw-data prototype entrypoints remain separate and are not an
authenticated package admission interface. No production trust root,
publisher identity enrollment, key rotation/revocation service, durable
installation identity, replay/rollback policy or package installation UI is
provided. Do not equate this experiment with an approved production
signature policy.

## Experimental local installation profile

The trusted host may explicitly approve installation through the existing
local registry. The exact envelope, supplied public key and fresh UUID
generation are persisted with the normalized manifest in one registry write.
The stored key is integrity metadata, not a source of publisher trust.
Installation and update stage the package disabled; activation and resource
approvals are separate. Restore re-verifies content and owner association.
A malformed signed record is preserved by the existing incomplete-snapshot
write barrier rather than silently converted to an unsigned module.

This profile accepts stable three-component decimal versions, ui:rail and
telemetry:read only, without generic actions or executable adapters. Updates
require a strictly greater version, the same pinned key and a fresh explicit
installation decision. Ordinary manifest updates, raw presentation bindings,
generic contributions and scoped adapter access are not available for these
signed rows. Verified binding checks the exact stored envelope and pin,
current manifest, generation and persisted snapshot; the resource policy
receives the generation separately from the signed content identity.

A completed storage write by another controller invalidates subsequent
checked operations on a stale signed binding. localStorage is neither a
cross-tab atomic transaction nor tamper-proof persistent storage; already
rendered pixels may remain until reprojection. No global rollback protection
after uninstall, restored old snapshots or malicious same-origin storage
modification is claimed. This does not enroll publisher keys, implement
rotation, provide a production trust store or expose a user-facing installer.
