import json
import tempfile
import unittest
from pathlib import Path

from scripts.version import check_repository, check_tag, parse_version, set_version


def make_project(root: Path, version: str = "1.1.0", *, include_legacy_flutter: bool = False) -> int:
    _, build_number = parse_version(version)
    if include_legacy_flutter:
        (root / "client").mkdir(parents=True)
    (root / "web").mkdir(parents=True)
    (root / "server/internal/modules").mkdir(parents=True)
    (root / "server/internal/modules/product_version.go").write_text(
        f'package modules\n\nconst CoreProductVersion = "{version}" // x-release-please-version\n',
        encoding="utf-8",
    )
    (root / "android/app").mkdir(parents=True)
    (root / "windows").mkdir(parents=True)
    (root / "VERSION").write_text(version + "\n", encoding="utf-8")
    (root / ".release-please-manifest.json").write_text(
        json.dumps({".": version}, indent=2) + "\n", encoding="utf-8"
    )
    if include_legacy_flutter:
        (root / "client/pubspec.yaml").write_text(
            f"name: hypercord_client\nversion: {version}+{build_number}\n", encoding="utf-8"
        )
    (root / "web/package.json").write_text(
        json.dumps({"name": "hypercord-web", "version": version}, indent=2) + "\n", encoding="utf-8"
    )
    (root / "web/package-lock.json").write_text(
        json.dumps(
            {"name": "hypercord-web", "version": version, "lockfileVersion": 3,
             "packages": {"": {"name": "hypercord-web", "version": version}}},
            indent=2,
        ) + "\n",
        encoding="utf-8",
    )
    (root / "android/app/build.gradle.kts").write_text(
        'val hyperCordVersion = rootProject.file("../VERSION").readText().trim()\n'
        "versionName = hyperCordVersion\nversionCode = androidVersionCode\n",
        encoding="utf-8",
    )
    (root / "windows/HyperCord.csproj").write_text("<Project />\n", encoding="utf-8")
    (root / "Directory.Build.props").write_text(
        "<Project><PropertyGroup>"
        "<HyperCordVersion>$([System.IO.File]::ReadAllText('$(MSBuildThisFileDirectory)VERSION').Trim())</HyperCordVersion>"
        "<Version Condition=\"'$(Version)' == ''\">$(HyperCordVersion)</Version>"
        "</PropertyGroup></Project>\n",
        encoding="utf-8",
    )
    for relative in ("Dockerfile",):
        (root / relative).write_text(
            "LABEL org.opencontainers.image.version=\\\"${HYPERCORD_VERSION}\\\" \\\n"
            "      org.opencontainers.image.revision=\\\"${HYPERCORD_REVISION}\\\"\n",
            encoding="utf-8",
        )
    return build_number


class VersionMetadataTests(unittest.TestCase):
    def test_stable_semver_and_android_build_number(self):
        self.assertEqual(parse_version("1.1.0"), ((1, 1, 0), 1_001_000))

    def test_rejects_non_stable_or_non_canonical_versions(self):
        for version in ("v1.1.0", "1.01.0", "1.1", "1.1.0-rc.1", "1.1000.0", "0.0.0"):
            with self.subTest(version=version), self.assertRaises(ValueError):
                parse_version(version)

    def test_repository_metadata_is_consistent(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            build_number = make_project(root)
            self.assertEqual(check_repository(root), ("1.1.0", build_number))

    def test_repository_without_retired_flutter_client_is_consistent(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            build_number = make_project(root)
            self.assertFalse((root / "client").exists())
            self.assertFalse((root / "server/Dockerfile").exists())
            self.assertEqual(check_repository(root), ("1.1.0", build_number))

    def test_detects_legacy_flutter_version_drift_when_present(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root, include_legacy_flutter=True)
            (root / "client/pubspec.yaml").write_text("version: 0.1.0+1\\n", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "client/pubspec.yaml"):
                check_repository(root)

    def test_detects_release_please_manifest_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            manifest_path = root / ".release-please-manifest.json"
            manifest_path.write_text('{".": "1.0.9"}\n', encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "release-please-manifest.json"):
                check_repository(root)

    def test_detects_web_lockfile_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            lock_path = root / "web/package-lock.json"
            lock = json.loads(lock_path.read_text(encoding="utf-8"))
            lock["packages"][""]["version"] = "0.2.0"
            lock_path.write_text(json.dumps(lock), encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "package-lock.json"):
                check_repository(root)

    def test_detects_compiled_core_product_version_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            path = root / "server/internal/modules/product_version.go"
            path.write_text('package modules\nconst CoreProductVersion = "1.0.0" // x-release-please-version\n')
            with self.assertRaisesRegex(ValueError, "product_version.go"):
                check_repository(root)
            set_version(root, "1.2.0")
            self.assertIn('CoreProductVersion = "1.2.0" // x-release-please-version', path.read_text())

    def test_version_set_rejects_missing_or_duplicate_core_marker_before_write(self):
        for marker in ('const CoreProductVersion = "1.1.0"\n',
                       'const CoreProductVersion = "1.1.0" // x-release-please-version\n' * 2):
            with self.subTest(marker=marker), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                make_project(root)
                path = root / "server/internal/modules/product_version.go"
                path.write_text("package modules\n" + marker)
                with self.assertRaisesRegex(ValueError, "product_version.go"):
                    check_repository(root)
                with self.assertRaisesRegex(ValueError, "product_version.go"):
                    set_version(root, "1.2.0")
                self.assertEqual((root / "VERSION").read_text(), "1.1.0\n")

    def test_release_tag_must_match_canonical_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            self.assertEqual(check_tag(root, "v1.1.0")[0], "1.1.0")
            with self.assertRaisesRegex(ValueError, "expected v1.1.0"):
                check_tag(root, "v1.2.0")

    def test_set_advances_all_mirrored_versions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            version, build_number = set_version(root, "1.2.0")
            self.assertEqual((version, build_number), ("1.2.0", 1_002_000))
            self.assertIn('CoreProductVersion = "1.2.0" // x-release-please-version',
                          (root / "server/internal/modules/product_version.go").read_text())
            self.assertEqual(json.loads((root / ".release-please-manifest.json").read_text()), {".": "1.2.0"})
            self.assertFalse((root / "client").exists())
            self.assertEqual(json.loads((root / "web/package.json").read_text())["version"], "1.2.0")
            lock = json.loads((root / "web/package-lock.json").read_text())
            self.assertEqual(lock["version"], "1.2.0")
            self.assertEqual(lock["packages"][""]["version"], "1.2.0")

    def test_set_updates_optional_legacy_flutter_mirror(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root, include_legacy_flutter=True)
            version, build_number = set_version(root, "1.2.0")
            self.assertEqual((version, build_number), ("1.2.0", 1_002_000))
            self.assertIn("version: 1.2.0+1002000", (root / "client/pubspec.yaml").read_text())

    def test_set_repairs_release_manifest_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            (root / ".release-please-manifest.json").write_text('{".": "1.0.9"}\n', encoding="utf-8")
            version, build_number = set_version(root, "1.2.0")
            self.assertEqual((version, build_number), ("1.2.0", 1_002_000))
            self.assertEqual(
                json.loads((root / ".release-please-manifest.json").read_text(encoding="utf-8")),
                {".": "1.2.0"},
            )

    def test_set_rejects_version_downgrade(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_project(root)
            with self.assertRaisesRegex(ValueError, "must be greater"):
                set_version(root, "1.0.9")


if __name__ == "__main__":
    unittest.main()
