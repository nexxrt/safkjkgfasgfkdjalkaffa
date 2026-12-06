#!/usr/bin/env python3
"""Read and validate HyperCord's single release-version source."""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

SEMVER_RE = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\Z")
MAX_ANDROID_VERSION_CODE = 2_100_000_000


def parse_version(value: str) -> tuple[tuple[int, int, int], int]:
    match = SEMVER_RE.fullmatch(value)
    if not match:
        raise ValueError(f"Invalid stable SemVer version: {value!r}; expected MAJOR.MINOR.PATCH")

    parts = tuple(int(part) for part in match.groups())
    if any(part > 999 for part in parts):
        raise ValueError("Each SemVer component must be between 0 and 999 for Android version-code mapping")

    major, minor, patch = parts
    build_number = major * 1_000_000 + minor * 1_000 + patch
    if not 1 <= build_number <= MAX_ANDROID_VERSION_CODE:
        raise ValueError(
            f"Derived Android build number {build_number} is outside the supported range "
            f"1..{MAX_ANDROID_VERSION_CODE}"
        )
    return parts, build_number


def read_version(root: Path) -> str:
    path = root / "VERSION"
    raw = path.read_text(encoding="utf-8")
    lines = raw.splitlines()
    if len(lines) != 1 or not lines[0] or lines[0] != lines[0].strip():
        raise ValueError("VERSION must contain exactly one non-empty version line")
    value = lines[0]
    parse_version(value)
    return value


def _require(condition: bool, errors: list[str], message: str) -> None:
    if not condition:
        errors.append(message)


def check_repository(root: Path) -> tuple[str, int]:
    version = read_version(root)
    _, build_number = parse_version(version)
    errors: list[str] = []

    pubspec_path = root / "client/pubspec.yaml"
    if pubspec_path.exists():
        pubspec = pubspec_path.read_text(encoding="utf-8")
        pubspec_match = re.search(r"^version:\s*([^\s#]+)\s*$", pubspec, re.MULTILINE)
        _require(
            pubspec_match is not None and pubspec_match.group(1) == f"{version}+{build_number}",
            errors,
            f"client/pubspec.yaml must declare version {version}+{build_number}",
        )

    release_manifest = json.loads((root / ".release-please-manifest.json").read_text(encoding="utf-8"))
    _require(
        isinstance(release_manifest, dict) and release_manifest.get(".") == version,
        errors,
        f".release-please-manifest.json root version must be {version}",
    )

    package = json.loads((root / "web/package.json").read_text(encoding="utf-8"))
    lock = json.loads((root / "web/package-lock.json").read_text(encoding="utf-8"))
    _require(package.get("version") == version, errors, f"web/package.json must declare version {version}")
    _require(lock.get("version") == version, errors, f"web/package-lock.json root version must be {version}")
    _require(
        isinstance(lock.get("packages"), dict)
        and isinstance(lock["packages"].get(""), dict)
        and lock["packages"][""].get("version") == version,
        errors,
        f"web/package-lock.json packages[''] version must be {version}",
    )

    android_gradle = (root / "android/app/build.gradle.kts").read_text(encoding="utf-8")
    for marker, message in (
        ('rootProject.file("../VERSION")', "Android Gradle must read the root VERSION file"),
        ("versionName = hyperCordVersion", "Android versionName must come from VERSION"),
        ("versionCode = androidVersionCode", "Android versionCode must be derived from VERSION"),
    ):
        _require(marker in android_gradle, errors, message)

    msbuild_props = (root / "Directory.Build.props").read_text(encoding="utf-8")
    _require(
        "$([System.IO.File]::ReadAllText('$(MSBuildThisFileDirectory)VERSION').Trim())" in msbuild_props,
        errors,
        "Directory.Build.props must read the root VERSION file",
    )
    _require(
        "<Version Condition=" in msbuild_props and "$(HyperCordVersion)</Version>" in msbuild_props,
        errors,
        "Directory.Build.props must set the .NET Version from HyperCordVersion",
    )
    windows_project = (root / "windows/HyperCord.csproj").read_text(encoding="utf-8")
    _require(
        re.search(r"<Version>[^<]+</Version>", windows_project) is None,
        errors,
        "windows/HyperCord.csproj must not hard-code a second product version",
    )

    linux_cargo_path = root / "linux/Cargo.toml"
    if linux_cargo_path.exists():
        cargo_text = linux_cargo_path.read_text(encoding="utf-8")
        cargo_match = re.search(r'^version\s*=\s*"([^"]+)"\s*$', cargo_text, re.MULTILINE)
        _require(
            cargo_match is not None and cargo_match.group(1) == version,
            errors,
            f"linux/Cargo.toml must declare version {version}",
        )

    linux_cargo_lock_path = root / "linux/Cargo.lock"
    if linux_cargo_lock_path.exists():
        cargo_lock_text = linux_cargo_lock_path.read_text(encoding="utf-8")
        lock_match = re.search(
            r'name\s*=\s*"hypercord-linux"\r?\nversion\s*=\s*"([^"]+)"',
            cargo_lock_text,
        )
        _require(
            lock_match is not None and lock_match.group(1) == version,
            errors,
            f"linux/Cargo.lock must declare hypercord-linux version {version}",
        )

    linux_tauri_path = root / "linux/tauri.conf.json"
    if linux_tauri_path.exists():
        tauri_conf = json.loads(linux_tauri_path.read_text(encoding="utf-8"))
        _require(
            tauri_conf.get("version") == version,
            errors,
            f"linux/tauri.conf.json must declare version {version}",
        )

    for relative in ("Dockerfile",):
        dockerfile = (root / relative).read_text(encoding="utf-8")
        _require(
            "org.opencontainers.image.version" in dockerfile,
            errors,
            f"{relative} must label the OCI image version",
        )
        _require(
            "org.opencontainers.image.revision" in dockerfile,
            errors,
            f"{relative} must label the OCI image revision",
        )

    if errors:
        raise ValueError("Version consistency check failed:\n- " + "\n- ".join(errors))
    return version, build_number


def check_tag(root: Path, tag: str) -> tuple[str, int]:
    version, build_number = check_repository(root)
    expected = f"v{version}"
    if tag != expected:
        raise ValueError(f"Release tag {tag!r} does not match VERSION; expected {expected}")
    return version, build_number


def set_version(root: Path, new_version: str) -> tuple[str, int]:
    _, new_build_number = parse_version(new_version)
    # VERSION is canonical. Do not require every mirror to be consistent
    # before repairing them; `set` is also the recovery path for mirror drift.
    current_version = read_version(root)
    current_parts, _ = parse_version(current_version)
    new_parts, _ = parse_version(new_version)
    if new_parts <= current_parts:
        raise ValueError(f"New version {new_version} must be greater than current VERSION {current_version}")

    pubspec_path = root / "client/pubspec.yaml"
    updated_pubspec: str | None = None
    if pubspec_path.exists():
        pubspec = pubspec_path.read_text(encoding="utf-8")
        updated_pubspec, count = re.subn(
            r"^version:\s*[^\s#]+\s*$",
            f"version: {new_version}+{new_build_number}",
            pubspec,
            count=1,
            flags=re.MULTILINE,
        )
        if count != 1:
            raise ValueError("Could not update exactly one version field in client/pubspec.yaml")

    manifest_path = root / ".release-please-manifest.json"
    release_manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    release_manifest["."] = new_version

    package_path = root / "web/package.json"
    package = json.loads(package_path.read_text(encoding="utf-8"))
    package["version"] = new_version

    lock_path = root / "web/package-lock.json"
    lock = json.loads(lock_path.read_text(encoding="utf-8"))
    lock["version"] = new_version
    lock.setdefault("packages", {}).setdefault("", {})["version"] = new_version

    (root / "VERSION").write_text(new_version + "\n", encoding="utf-8")
    manifest_path.write_text(json.dumps(release_manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if updated_pubspec is not None:
        pubspec_path.write_text(updated_pubspec, encoding="utf-8")
    package_path.write_text(json.dumps(package, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    lock_path.write_text(json.dumps(lock, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    linux_cargo_path = root / "linux/Cargo.toml"
    if linux_cargo_path.exists():
        cargo_text = linux_cargo_path.read_text(encoding="utf-8")
        updated_cargo, count = re.subn(
            r'^version\s*=\s*"[^"]+"\s*$',
            f'version = "{new_version}"',
            cargo_text,
            count=1,
            flags=re.MULTILINE,
        )
        if count != 1:
            raise ValueError("Could not update exactly one version field in linux/Cargo.toml")
        linux_cargo_path.write_text(updated_cargo, encoding="utf-8")

    linux_cargo_lock_path = root / "linux/Cargo.lock"
    if linux_cargo_lock_path.exists():
        cargo_lock_text = linux_cargo_lock_path.read_text(encoding="utf-8")
        updated_cargo_lock, count = re.subn(
            r'(name\s*=\s*"hypercord-linux"\r?\nversion\s*=\s*")[^"]+(")',
            rf'\g<1>{new_version}\g<2>',
            cargo_lock_text,
            count=1,
        )
        if count != 1:
            raise ValueError("Could not update hypercord-linux version in linux/Cargo.lock")
        linux_cargo_lock_path.write_text(updated_cargo_lock, encoding="utf-8")

    linux_tauri_path = root / "linux/tauri.conf.json"
    if linux_tauri_path.exists():
        tauri_conf = json.loads(linux_tauri_path.read_text(encoding="utf-8"))
        tauri_conf["version"] = new_version
        linux_tauri_path.write_text(json.dumps(tauri_conf, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    return check_repository(root)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    subparsers = parser.add_subparsers(dest="command", required=True)
    subparsers.add_parser("check", help="validate every checked-in project version")
    get_parser = subparsers.add_parser("get", help="print a canonical version field")
    get_parser.add_argument("field", choices=("version", "build-number"))
    tag_parser = subparsers.add_parser("check-tag", help="require a tag matching VERSION")
    tag_parser.add_argument("tag")
    set_parser = subparsers.add_parser("set", help="advance all mirrored project versions")
    set_parser.add_argument("version")
    args = parser.parse_args(argv)

    try:
        if args.command == "check":
            version, build_number = check_repository(args.root)
            print(f"HyperCord version metadata is consistent: {version} (build {build_number})")
        elif args.command == "get":
            version = read_version(args.root)
            _, build_number = parse_version(version)
            print(version if args.field == "version" else build_number)
        elif args.command == "check-tag":
            version, build_number = check_tag(args.root, args.tag)
            print(f"Release tag {args.tag} matches HyperCord {version} (build {build_number})")
        elif args.command == "set":
            version, build_number = set_version(args.root, args.version)
            print(f"Updated HyperCord version metadata to {version} (build {build_number})")
    except (OSError, json.JSONDecodeError, ValueError) as exc:
        print(f"version error: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
