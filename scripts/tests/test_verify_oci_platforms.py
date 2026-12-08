import hashlib
import io
import json
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from scripts.verify_oci_platforms import collect_platforms, verify_oci_archive, verify_oci_binaries


def _json_bytes(value):
    return json.dumps(value, separators=(",", ":")).encode("utf-8")


def _add_bytes(archive, name, payload):
    info = tarfile.TarInfo(name)
    info.size = len(payload)
    archive.addfile(info, io.BytesIO(payload))


def make_oci_archive(path: Path, *, include_arm64=True, corrupt_nested_digest=False, omit_nested_blob=False):
    manifests = [
        {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": "sha256:" + "1" * 64,
            "platform": {"os": "linux", "architecture": "amd64"},
        },
    ]
    if include_arm64:
        manifests.append(
            {
                "mediaType": "application/vnd.oci.image.manifest.v1+json",
                "digest": "sha256:" + "2" * 64,
                "platform": {"os": "linux", "architecture": "arm64"},
            }
        )
    # BuildKit adds SBOM/provenance attestation manifests with unknown platform.
    manifests.append(
        {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": "sha256:" + "3" * 64,
            "platform": {"os": "unknown", "architecture": "unknown"},
        }
    )
    nested_bytes = _json_bytes({"schemaVersion": 2, "manifests": manifests})
    actual_digest = hashlib.sha256(nested_bytes).hexdigest()
    declared_digest = (("0" * 64) if corrupt_nested_digest else actual_digest)
    root = {
        "schemaVersion": 2,
        "manifests": [
            {
                "mediaType": "application/vnd.oci.image.index.v1+json",
                "digest": f"sha256:{declared_digest}",
            }
        ],
    }
    with tarfile.open(path, "w") as archive:
        _add_bytes(archive, "index.json", _json_bytes(root))
        if not omit_nested_blob:
            _add_bytes(archive, f"blobs/sha256/{declared_digest}", nested_bytes)


def _elf_header(machine: int) -> bytes:
    header = bytearray(64)
    header[:4] = b"\x7fELF"
    header[4] = 2  # ELF64
    header[5] = 1  # little endian
    header[6] = 1  # current ELF version
    header[18:20] = machine.to_bytes(2, "little")
    return bytes(header)


def make_oci_binary_archive(
    path: Path,
    *,
    arm64_machine: int = 183,
    include_mcp: bool = True,
    arm64_config_arch: str = "arm64",
) -> None:
    blobs = {}
    descriptors = []

    def add_blob(payload: bytes) -> str:
        digest = hashlib.sha256(payload).hexdigest()
        blobs[digest] = payload
        return f"sha256:{digest}"

    for architecture, machine in (("amd64", 62), ("arm64", arm64_machine)):
        config_arch = arm64_config_arch if architecture == "arm64" else architecture
        config_digest = add_blob(_json_bytes({"os": "linux", "architecture": config_arch}))

        layer_buffer = io.BytesIO()
        with tarfile.open(fileobj=layer_buffer, mode="w:gz") as layer:
            for binary_path in ("app/hypercord-server", "app/hypercord-mcp", "app/hypercord-kanban-bot"):
                if binary_path.endswith("hypercord-mcp") and not include_mcp:
                    continue
                payload = _elf_header(machine)
                info = tarfile.TarInfo(binary_path)
                info.size = len(payload)
                info.mode = 0o755
                layer.addfile(info, io.BytesIO(payload))
        layer_digest = add_blob(layer_buffer.getvalue())

        manifest = {
            "schemaVersion": 2,
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "config": {
                "mediaType": "application/vnd.oci.image.config.v1+json",
                "digest": config_digest,
            },
            "layers": [
                {
                    "mediaType": "application/vnd.oci.image.layer.v1.tar+gzip",
                    "digest": layer_digest,
                }
            ],
        }
        manifest_digest = add_blob(_json_bytes(manifest))
        descriptors.append(
            {
                "mediaType": "application/vnd.oci.image.manifest.v1+json",
                "digest": manifest_digest,
                "platform": {"os": "linux", "architecture": architecture},
            }
        )

    root = {"schemaVersion": 2, "manifests": descriptors}
    with tarfile.open(path, "w") as archive:
        _add_bytes(archive, "index.json", _json_bytes(root))
        for digest, payload in blobs.items():
            _add_bytes(archive, f"blobs/sha256/{digest}", payload)


class OciPlatformVerifierTests(unittest.TestCase):
    def test_recursively_finds_amd64_and_arm64_in_nested_index(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_archive(path)
            found = verify_oci_archive(path, {"linux/amd64", "linux/arm64"})
        self.assertIn("linux/amd64", found)
        self.assertIn("linux/arm64", found)
        self.assertNotIn("unknown/unknown", found)

    def test_rejects_missing_required_architecture(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_archive(path, include_arm64=False)
            with self.assertRaisesRegex(ValueError, "linux/arm64"):
                verify_oci_archive(path, {"linux/amd64", "linux/arm64"})

    def test_verifies_nested_index_digest(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_archive(path, corrupt_nested_digest=True)
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "digest verification failed"):
                    collect_platforms(archive)

    def test_rejects_missing_nested_index_blob(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_archive(path, omit_nested_blob=True)
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "descriptor blob is missing"):
                    collect_platforms(archive)

    def test_rejects_missing_root_index(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            with tarfile.open(path, "w"):
                pass
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "index.json"):
                    collect_platforms(archive)

    def test_rejects_empty_required_platform_set(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_archive(path)
            with self.assertRaisesRegex(ValueError, "At least one required platform"):
                verify_oci_archive(path, set())


    def test_rejects_non_object_root_index(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            with tarfile.open(path, "w") as archive:
                _add_bytes(archive, "index.json", b"[]")
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "Invalid OCI image index"):
                    collect_platforms(archive)

    def test_rejects_non_object_descriptor(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            with tarfile.open(path, "w") as archive:
                _add_bytes(archive, "index.json", _json_bytes({"schemaVersion": 2, "manifests": [None]}))
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "Invalid OCI image descriptor"):
                    collect_platforms(archive)

    def test_rejects_non_object_platform(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            descriptor = {
                "mediaType": "application/vnd.oci.image.manifest.v1+json",
                "digest": "sha256:" + "1" * 64,
                "platform": "linux/amd64",
            }
            with tarfile.open(path, "w") as archive:
                _add_bytes(archive, "index.json", _json_bytes({"schemaVersion": 2, "manifests": [descriptor]}))
            with tarfile.open(path, "r:*") as archive:
                with self.assertRaisesRegex(ValueError, "Invalid OCI platform descriptor"):
                    collect_platforms(archive)

    def test_rejects_oversized_root_index_before_parsing(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            with tarfile.open(path, "w") as archive:
                _add_bytes(archive, "index.json", b" " * 33)
            with patch("scripts.verify_oci_platforms.MAX_INDEX_BYTES", 32):
                with tarfile.open(path, "r:*") as archive:
                    with self.assertRaisesRegex(ValueError, "safety limit"):
                        collect_platforms(archive)


    def test_verifies_go_binary_architecture_for_required_platforms(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_binary_archive(path)
            found = verify_oci_binaries(path, {"linux/amd64", "linux/arm64"})
        self.assertEqual(
            found["linux/amd64"],
            {"hypercord-server": 62, "hypercord-mcp": 62, "hypercord-kanban-bot": 62},
        )
        self.assertEqual(
            found["linux/arm64"],
            {"hypercord-server": 183, "hypercord-mcp": 183, "hypercord-kanban-bot": 183},
        )

    def test_rejects_go_binary_with_wrong_target_architecture(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_binary_archive(path, arm64_machine=62)
            with self.assertRaisesRegex(ValueError, "linux/arm64 hypercord-server has ELF e_machine=62"):
                verify_oci_binaries(path, {"linux/amd64", "linux/arm64"})

    def test_rejects_missing_go_binary(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_binary_archive(path, include_mcp=False)
            with self.assertRaisesRegex(ValueError, "missing Go binaries.*hypercord-mcp"):
                verify_oci_binaries(path, {"linux/amd64", "linux/arm64"})

    def test_rejects_image_config_that_disagrees_with_platform_descriptor(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_binary_archive(path, arm64_config_arch="amd64")
            with self.assertRaisesRegex(ValueError, "image config does not match declared platform linux/arm64"):
                verify_oci_binaries(path, {"linux/amd64", "linux/arm64"})

    def test_rejects_unsupported_binary_architecture(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "image.oci.tar"
            make_oci_binary_archive(path)
            with self.assertRaisesRegex(ValueError, "does not support linux/ppc64le"):
                verify_oci_binaries(path, {"linux/ppc64le"})


if __name__ == "__main__":
    unittest.main()
