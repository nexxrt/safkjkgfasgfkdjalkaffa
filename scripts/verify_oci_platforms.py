#!/usr/bin/env python3
"""Verify OCI platform descriptors and the architecture of shipped Go binaries."""

from __future__ import annotations

import argparse
import hashlib
import io
import json
import re
import tarfile
from pathlib import Path
from typing import Any

INDEX_MEDIA_TYPES = {
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
}
IMAGE_MANIFEST_MEDIA_TYPES = {
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
}
GO_BINARY_PATHS = ("app/hypercord-server", "app/hypercord-mcp", "app/hypercord-kanban-bot")
ELF_MACHINES = {"amd64": 62, "arm64": 183}
MAX_INDEX_DEPTH = 4
MAX_DESCRIPTORS = 10_000
MAX_INDEX_BYTES = 16 * 1024 * 1024
MAX_LAYER_BYTES = 512 * 1024 * 1024


def _read_archive_member(
    archive: tarfile.TarFile,
    path: str,
    *,
    missing_message: str,
    max_bytes: int | None = None,
) -> bytes:
    if max_bytes is None:
        max_bytes = MAX_INDEX_BYTES
    try:
        info = archive.getmember(path)
    except KeyError as exc:
        raise ValueError(missing_message) from exc
    if not info.isfile():
        raise ValueError(missing_message)
    if info.size > max_bytes:
        raise ValueError(f"OCI archive member exceeds the {max_bytes}-byte safety limit: {path}")

    member = archive.extractfile(info)
    if member is None:
        raise ValueError(missing_message)
    payload = member.read(max_bytes + 1)
    if len(payload) > max_bytes:
        raise ValueError(f"OCI archive member exceeds the {max_bytes}-byte safety limit: {path}")
    if len(payload) != info.size:
        raise ValueError(f"OCI archive member is truncated: {path}")
    return payload


def _read_blob(
    archive: tarfile.TarFile,
    digest: str,
    *,
    max_bytes: int = MAX_INDEX_BYTES,
) -> bytes:
    algorithm, separator, value = digest.partition(":")
    if not separator or algorithm != "sha256" or not re.fullmatch(r"[0-9a-f]{64}", value):
        raise ValueError(f"Unsupported or malformed OCI descriptor digest: {digest!r}")

    path = f"blobs/{algorithm}/{value}"
    payload = _read_archive_member(
        archive,
        path,
        missing_message=f"OCI descriptor blob is missing: {path}",
        max_bytes=max_bytes,
    )
    if hashlib.sha256(payload).hexdigest() != value:
        raise ValueError(f"OCI descriptor digest verification failed: {digest}")
    return payload


def _load_root_index(archive: tarfile.TarFile) -> dict[str, Any]:
    root_payload = _read_archive_member(
        archive,
        "index.json",
        missing_message="OCI archive does not contain index.json",
    )
    try:
        root = json.loads(root_payload)
    except (json.JSONDecodeError, UnicodeDecodeError) as exc:
        raise ValueError(f"OCI root index.json is not valid JSON: {exc}") from exc
    if not isinstance(root, dict) or root.get("schemaVersion") != 2:
        raise ValueError("Invalid OCI image index")
    return root


def _collect_index_descriptors(
    archive: tarfile.TarFile,
) -> tuple[set[str], dict[str, dict[str, Any]]]:
    """Recursively collect concrete platforms and their image-manifest descriptors."""
    root = _load_root_index(archive)
    platforms: set[str] = set()
    image_descriptors: dict[str, dict[str, Any]] = {}
    visited_indexes: set[str] = set()
    descriptor_count = 0

    def collect(index: dict[str, Any], depth: int = 0) -> None:
        nonlocal descriptor_count
        if depth > MAX_INDEX_DEPTH:
            raise ValueError("OCI index nesting exceeds the supported depth")
        if not isinstance(index, dict) or index.get("schemaVersion") != 2:
            raise ValueError("Invalid OCI image index")
        manifests = index.get("manifests")
        if not isinstance(manifests, list):
            raise ValueError("Invalid OCI image index")

        for descriptor in manifests:
            descriptor_count += 1
            if descriptor_count > MAX_DESCRIPTORS:
                raise ValueError("OCI index contains too many descriptors")
            if not isinstance(descriptor, dict):
                raise ValueError("Invalid OCI image descriptor")

            platform = descriptor.get("platform")
            if platform is None:
                platform = {}
            elif not isinstance(platform, dict):
                raise ValueError("Invalid OCI platform descriptor")
            os_name = platform.get("os")
            architecture = platform.get("architecture")
            if os_name is not None and not isinstance(os_name, str):
                raise ValueError("Invalid OCI platform operating system")
            if architecture is not None and not isinstance(architecture, str):
                raise ValueError("Invalid OCI platform architecture")

            platform_name = None
            if os_name and architecture and os_name != "unknown" and architecture != "unknown":
                platform_name = f"{os_name}/{architecture}"
                platforms.add(platform_name)

            media_type = descriptor.get("mediaType")
            if media_type is not None and not isinstance(media_type, str):
                raise ValueError("Invalid OCI descriptor media type")

            if media_type in IMAGE_MANIFEST_MEDIA_TYPES and platform_name:
                if platform_name in image_descriptors:
                    raise ValueError(f"OCI index contains duplicate image manifests for {platform_name}")
                image_descriptors[platform_name] = descriptor

            if media_type in INDEX_MEDIA_TYPES:
                digest = descriptor.get("digest")
                if not isinstance(digest, str):
                    raise ValueError("Nested OCI index descriptor has no valid digest")
                if digest in visited_indexes:
                    continue
                visited_indexes.add(digest)
                try:
                    nested = json.loads(_read_blob(archive, digest))
                except (json.JSONDecodeError, UnicodeDecodeError) as exc:
                    raise ValueError(f"Nested OCI index {digest} is not valid JSON: {exc}") from exc
                collect(nested, depth + 1)

    collect(root)
    return platforms, image_descriptors


def collect_platforms(archive: tarfile.TarFile) -> set[str]:
    """Read the OCI root index and recursively collect concrete platform descriptors."""
    platforms, _ = _collect_index_descriptors(archive)
    return platforms


def verify_oci_archive(path: Path, required: set[str]) -> set[str]:
    if not required:
        raise ValueError("At least one required platform must be supplied")
    with tarfile.open(path, "r:*") as archive:
        found = collect_platforms(archive)
    missing = required - found
    if missing:
        raise ValueError(
            f"Multi-platform OCI index missing: {sorted(missing)}; found: {sorted(found)}"
        )
    return found


def _elf_machine(header: bytes, *, binary: str, platform: str) -> int:
    if len(header) < 20 or header[:4] != b"\x7fELF":
        raise ValueError(f"OCI {platform} image contains a non-ELF or truncated {binary}")
    if header[5] == 1:
        byte_order = "little"
    elif header[5] == 2:
        byte_order = "big"
    else:
        raise ValueError(f"OCI {platform} image contains an ELF {binary} with invalid byte order")
    return int.from_bytes(header[18:20], byte_order)


def verify_oci_binaries(path: Path, required: set[str]) -> dict[str, dict[str, int]]:
    """Verify each required Linux image contains both Go binaries for its declared CPU arch."""
    if not required:
        raise ValueError("At least one required platform must be supplied")
    for platform in required:
        os_name, separator, architecture = platform.partition("/")
        if not separator or os_name != "linux" or architecture not in ELF_MACHINES:
            raise ValueError(f"Go binary architecture verification does not support {platform}")

    results: dict[str, dict[str, int]] = {}
    with tarfile.open(path, "r:*") as archive:
        platforms, descriptors = _collect_index_descriptors(archive)
        missing_platforms = required - platforms
        if missing_platforms:
            raise ValueError(f"Cannot verify binaries; OCI platforms missing: {sorted(missing_platforms)}")

        for platform in sorted(required):
            os_name, _, architecture = platform.partition("/")
            descriptor = descriptors.get(platform)
            if descriptor is None:
                raise ValueError(f"OCI platform {platform} has no image-manifest descriptor")

            manifest_digest = descriptor.get("digest")
            if not isinstance(manifest_digest, str):
                raise ValueError(f"OCI platform {platform} image manifest has no digest")
            try:
                manifest = json.loads(_read_blob(archive, manifest_digest))
            except (json.JSONDecodeError, UnicodeDecodeError) as exc:
                raise ValueError(f"OCI platform {platform} image manifest is not valid JSON: {exc}") from exc
            if not isinstance(manifest, dict) or manifest.get("schemaVersion") != 2:
                raise ValueError(f"OCI platform {platform} has an invalid image manifest")

            config_descriptor = manifest.get("config")
            if not isinstance(config_descriptor, dict) or not isinstance(config_descriptor.get("digest"), str):
                raise ValueError(f"OCI platform {platform} image manifest has no valid config descriptor")
            try:
                config = json.loads(_read_blob(archive, config_descriptor["digest"]))
            except (json.JSONDecodeError, UnicodeDecodeError) as exc:
                raise ValueError(f"OCI platform {platform} image config is not valid JSON: {exc}") from exc
            if not isinstance(config, dict) or config.get("os") != os_name or config.get("architecture") != architecture:
                raise ValueError(
                    f"OCI image config does not match declared platform {platform}: "
                    f"{config.get('os') if isinstance(config, dict) else None}/"
                    f"{config.get('architecture') if isinstance(config, dict) else None}"
                )

            layers = manifest.get("layers")
            if not isinstance(layers, list):
                raise ValueError(f"OCI platform {platform} image manifest has no layer list")
            binaries: dict[str, int] = {}
            for layer_descriptor in layers:
                if not isinstance(layer_descriptor, dict) or not isinstance(layer_descriptor.get("digest"), str):
                    raise ValueError(f"OCI platform {platform} contains an invalid layer descriptor")
                layer_data = _read_blob(archive, layer_descriptor["digest"], max_bytes=MAX_LAYER_BYTES)
                try:
                    with tarfile.open(fileobj=io.BytesIO(layer_data), mode="r:*") as layer_archive:
                        for member in layer_archive:
                            name = member.name
                            while name.startswith("./"):
                                name = name[2:]
                            if name not in GO_BINARY_PATHS:
                                continue
                            if not member.isfile():
                                raise ValueError(f"OCI {platform} {name} is not a regular file")
                            if name in binaries:
                                raise ValueError(f"OCI {platform} contains duplicate copies of {name}")
                            stream = layer_archive.extractfile(member)
                            if stream is None:
                                raise ValueError(f"OCI {platform} cannot read {name}")
                            binary_name = name.rsplit("/", 1)[-1]
                            binaries[name] = _elf_machine(stream.read(64), binary=binary_name, platform=platform)
                except tarfile.TarError as exc:
                    raise ValueError(f"OCI {platform} contains an unreadable image layer: {exc}") from exc

            missing_binaries = set(GO_BINARY_PATHS) - set(binaries)
            if missing_binaries:
                raise ValueError(f"OCI {platform} image is missing Go binaries: {sorted(missing_binaries)}")

            expected_machine = ELF_MACHINES[architecture]
            for binary_path, machine in binaries.items():
                if machine != expected_machine:
                    binary_name = binary_path.rsplit("/", 1)[-1]
                    raise ValueError(
                        f"OCI {platform} {binary_name} has ELF e_machine={machine}; "
                        f"expected {expected_machine}"
                    )
            results[platform] = {
                binary_path.rsplit("/", 1)[-1]: machine
                for binary_path, machine in binaries.items()
            }

    return results


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path, help="Buildx OCI archive (type=oci tarball)")
    parser.add_argument(
        "--require",
        action="append",
        dest="required",
        default=[],
        metavar="OS/ARCH",
        help="required platform; may be repeated",
    )
    args = parser.parse_args()
    required = set(args.required)
    try:
        found = verify_oci_archive(args.archive, required)
        binaries = verify_oci_binaries(args.archive, required)
    except (OSError, tarfile.TarError, json.JSONDecodeError, ValueError) as exc:
        parser.error(str(exc))
    print(f"Verified OCI platforms: {', '.join(sorted(required))}")
    print(f"Verified Go binary architectures: {', '.join(sorted(binaries))}")
    print(f"Additional OCI platforms: {', '.join(sorted(found - required)) or 'none'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
