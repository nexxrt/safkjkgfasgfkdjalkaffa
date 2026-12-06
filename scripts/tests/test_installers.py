"""Behavioral mock tests for one-line client and server installers."""

from __future__ import annotations

import hashlib
import os
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
INSTALL_SERVER = ROOT / "scripts" / "install-server.sh"
INSTALL_CLIENT = ROOT / "scripts" / "install-client.sh"
INSTALL_PS1 = ROOT / "scripts" / "install-client.ps1"


def _is_working_bash(candidate: str) -> bool:
    try:
        res = subprocess.run([candidate, "--version"], capture_output=True, text=True, timeout=5)
        return res.returncode == 0 and "bash" in (res.stdout + res.stderr).lower()
    except OSError:
        return False


def _find_bash() -> str | None:
    if os.name != "nt":
        found = shutil.which("bash")
        return found if found and _is_working_bash(found) else None
    candidates = [
        r"C:\Users\admin\tools\git\usr\bin\sh.exe",
        r"C:\Users\admin\tools\git\bin\sh.exe",
        r"C:\Program Files\Git\usr\bin\bash.exe",
        r"C:\Program Files\Git\bin\bash.exe",
        r"C:\Program Files\Git\usr\bin\sh.exe",
    ]
    for c in candidates:
        if Path(c).is_file() and _is_working_bash(c):
            return c
    found = shutil.which("bash")
    if found and "system32" not in found.lower() and "windowsapps" not in found.lower() and _is_working_bash(found):
        return found
    return None


def _to_bash_path(p: Path) -> str:
    s = str(p.resolve())
    if os.name == "nt" and len(s) >= 2 and s[1] == ":":
        drive = s[0].lower()
        rest = s[2:].replace("\\", "/")
        return f"/{drive}{rest}"
    return s


def _make_executable(path: Path, content: str) -> None:
    path.write_text(content, encoding="utf-8", newline="\n")
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


def _lf_script_copy(script: Path, work_dir: Path) -> Path:
    """Return a pure-LF copy when running under Windows core.autocrlf=true worktrees."""
    if os.name != "nt":
        return script
    dst = work_dir / script.name
    dst.write_bytes(script.read_bytes().replace(b"\r\n", b"\n"))
    return dst


def _ensure_posix_shims_on_windows(mock_bin: Path, bash_dir: Path) -> None:
    """Provide minimal Python-backed shims for coreutils absent from MinGit on Windows hosts."""
    if os.name != "nt":
        return
    py = _to_bash_path(Path(sys.executable))

    def needs(cmd: str) -> bool:
        return not (bash_dir / f"{cmd}.exe").is_file() and not (mock_bin / cmd).is_file()

    if needs("chmod"):
        _make_executable(mock_bin / "chmod", "#!/bin/sh\nexit 0\n")
    if needs("mktemp"):
        _make_executable(
            mock_bin / "mktemp",
            f'#!/bin/sh\n"{py}" -c "import tempfile; d=tempfile.mkdtemp(); print(\'/\'+d[0].lower()+d[2:].replace(\'\\\\\',\'/\'))"\n',
        )
    if needs("sha256sum"):
        _make_executable(
            mock_bin / "sha256sum",
            f'#!/bin/sh\n"{py}" -c "import hashlib,sys,pathlib; p=sys.argv[1]; p=(p[1]+\':\'+p[2:]) if len(p)>2 and p[0]==\'/\' and p[2]==\'/\' else p; print(hashlib.sha256(pathlib.Path(p).read_bytes()).hexdigest()+\'  \'+sys.argv[1])" "$1"\n',
        )
    if needs("install"):
        _make_executable(
            mock_bin / "install",
            '#!/bin/sh\nif [ "$1" = "-m" ]; then shift 2; fi\ncp "$1" "$2"\n',
        )
    if needs("tar"):
        _make_executable(
            mock_bin / "tar",
            f'#!/bin/sh\n"{py}" -c "import tarfile,sys; fix=lambda p: (p[1]+\':\'+p[2:]) if len(p)>2 and p[0]==\'/\' and p[2]==\'/\' else p; tarfile.open(fix(sys.argv[1]), \'r:gz\').extractall(fix(sys.argv[2]))" "$2" "$4"\n',
        )
    if needs("basename"):
        _make_executable(
            mock_bin / "basename",
            '#!/bin/sh\nprintf \'%s\\n\' "${1##*/}"\n',
        )


class InstallerScriptsTests(unittest.TestCase):
    def setUp(self) -> None:
        self.bash = _find_bash()

    def _run_bash_script(
        self,
        script: Path,
        args: list[str],
        env_extra: dict[str, str],
        mock_bin: Path,
        work_dir: Path,
    ) -> subprocess.CompletedProcess[str]:
        assert self.bash is not None
        script_path = _lf_script_copy(script, work_dir)
        env = os.environ.copy()
        if os.name == "nt":
            # Ensure Git Bash usr/bin is available alongside mock_bin ahead of Windows system tools
            bash_dir = Path(self.bash).parent
            _ensure_posix_shims_on_windows(mock_bin, bash_dir)
            env["PATH"] = f"{mock_bin};{bash_dir};{env.get('PATH', '')}"
        else:
            env["PATH"] = f"{mock_bin}:{env.get('PATH', '')}"
        env.update(env_extra)
        return subprocess.run(
            [self.bash, _to_bash_path(script_path), *args],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )

    def test_bash_syntax_valid(self) -> None:
        if not self.bash:
            self.skipTest("bash not available on host")
        with tempfile.TemporaryDirectory() as td:
            work_dir = Path(td)
            for script in (INSTALL_SERVER, INSTALL_CLIENT):
                copy = _lf_script_copy(script, work_dir)
                res = subprocess.run([self.bash, "-n", _to_bash_path(copy)], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, f"bash -n failed for {script}: {res.stderr}")

    def test_install_client_sh_happy_path_and_sha256_tamper_rejection(self) -> None:
        if not self.bash:
            self.skipTest("bash not available on host")
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            mock_bin = root / "bin"
            fixtures = root / "fixtures"
            install_dir = root / "out_bin"
            fake_home = root / "home"
            mock_bin.mkdir()
            fixtures.mkdir()
            fake_home.mkdir()

            # Build real desktop tar.gz + mcp binary fixtures and valid SHA256SUMS.
            desktop_bin = fixtures / "hypercord-linux"
            desktop_bin.write_text("#!/bin/sh\necho hypercord-linux\n", encoding="utf-8", newline="\n")
            tar_path = fixtures / "HyperCord-linux-x86_64.tar.gz"
            with tarfile.open(tar_path, "w:gz") as tf:
                tf.add(desktop_bin, arcname="hypercord-linux")

            mcp_bin = fixtures / "hypercord-mcp-linux-amd64"
            mcp_bin.write_text("#!/bin/sh\necho hypercord-mcp\n", encoding="utf-8", newline="\n")

            h_tar = hashlib.sha256(tar_path.read_bytes()).hexdigest()
            h_mcp = hashlib.sha256(mcp_bin.read_bytes()).hexdigest()
            (fixtures / "SHA256SUMS").write_text(
                f"{h_tar}  HyperCord-linux-x86_64.tar.gz\n{h_mcp} *hypercord-mcp-linux-amd64\n",
                encoding="utf-8",
                newline="\n",
            )
            # Single-line minified JSON with TWO tag_name fields to verify non-greedy extraction!
            (fixtures / "latest.json").write_text(
                '{"tag_name":"v1.6.0","assets":[{"tag_name":"v0.0.1-wrong"}]}',
                encoding="utf-8",
                newline="\n",
            )

            # Mock uname -> x86_64 and mock curl reading from fixtures/.
            _make_executable(mock_bin / "uname", "#!/bin/sh\necho x86_64\n")
            fx_bash = _to_bash_path(fixtures)
            _make_executable(
                mock_bin / "curl",
                f"""#!/bin/sh
out=""
url=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    --proto|--tlsv1.2|-fsSL) shift ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  */releases/latest)
    if [ -n "$out" ]; then cp "{fx_bash}/latest.json" "$out"; else cat "{fx_bash}/latest.json"; fi
    ;;
  */SHA256SUMS) cp "{fx_bash}/SHA256SUMS" "$out" ;;
  */HyperCord-linux-x86_64.tar.gz) cp "{fx_bash}/HyperCord-linux-x86_64.tar.gz" "$out" ;;
  */hypercord-mcp-linux-amd64) cp "{fx_bash}/hypercord-mcp-linux-amd64" "$out" ;;
  *) echo "unexpected curl url: $url" >&2; exit 22 ;;
esac
""",
            )

            base_env = {"HOME": _to_bash_path(fake_home)}

            # 1. Missing --version arg MUST fail cleanly.
            bad_arg = self._run_bash_script(INSTALL_CLIENT, ["--version"], base_env, mock_bin, root)
            self.assertNotEqual(bad_arg.returncode, 0)

            # 2. Malicious HYPERCORD_VERSION via env MUST be rejected.
            bad_tag = self._run_bash_script(
                INSTALL_CLIENT,
                ["--mcp-only", "--dir", _to_bash_path(install_dir)],
                {**base_env, "HYPERCORD_VERSION": "../../evil"},
                mock_bin,
                root,
            )
            self.assertNotEqual(bad_tag.returncode, 0)

            # 3. Happy path: resolves v1.6.0 from minified JSON, verifies SHA-256, installs Desktop + MCP + .desktop.
            ok = self._run_bash_script(
                INSTALL_CLIENT,
                ["--mcp", "--dir", _to_bash_path(install_dir)],
                base_env,
                mock_bin,
                root,
            )
            self.assertEqual(ok.returncode, 0, f"stdout={ok.stdout}\nstderr={ok.stderr}")
            self.assertTrue((install_dir / "hypercord-linux").is_file())
            self.assertTrue((install_dir / "hypercord-mcp").is_file())
            self.assertTrue((fake_home / ".local" / "share" / "applications" / "hypercord.desktop").is_file())

            # 4. Tampered artifact MUST fail SHA-256 verification and NOT overwrite installed binary!
            mcp_bin.write_text("TAMPERED", encoding="utf-8")
            tampered_dir = root / "tampered_out"
            bad_sha = self._run_bash_script(
                INSTALL_CLIENT,
                ["--mcp-only", "--version", "v1.6.0", "--dir", _to_bash_path(tampered_dir)],
                base_env,
                mock_bin,
                root,
            )
            self.assertNotEqual(bad_sha.returncode, 0)
            self.assertIn("SHA-256 verification FAILED", bad_sha.stderr)
            self.assertFalse((tampered_dir / "hypercord-mcp").exists())

    def test_install_server_sh_happy_path_env_preservation_and_injection_guards(self) -> None:
        if not self.bash:
            self.skipTest("bash not available on host")
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            mock_bin = root / "bin"
            install_dir = root / "srv"
            docker_log = root / "docker.log"
            mock_bin.mkdir()

            dlog_bash = _to_bash_path(docker_log)
            _make_executable(
                mock_bin / "docker",
                f"""#!/bin/sh
printf '%s\\n' "$*" >> "{dlog_bash}"
exit 0
""",
            )
            _make_executable(
                mock_bin / "openssl",
                "#!/bin/sh\nprintf '0123456789abcdef0123456789abcdef0123456789abcdef\\n'\n",
            )
            _make_executable(
                mock_bin / "curl",
                """#!/bin/sh
out=""
url=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    --proto|--tlsv1.2|-fsSL) shift ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  */releases/latest)
    printf '{"tag_name":"v1.6.0","other":{"tag_name":"v9.9.9"}}'
    ;;
  *)
    printf '# fetched %s\\n' "$url" > "$out"
    ;;
esac
""",
            )

            # 1. Invalid tag via env MUST fail.
            bad_tag = self._run_bash_script(
                INSTALL_SERVER,
                [],
                {"HYPERCORD_DIR": _to_bash_path(install_dir), "HYPERCORD_DOMAIN": "hc.example.com", "HYPERCORD_VERSION": "bad/tag"},
                mock_bin,
                root,
            )
            self.assertNotEqual(bad_tag.returncode, 0)

            # 2. Invalid DOMAIN with shell/env injection characters MUST fail.
            bad_dom = self._run_bash_script(
                INSTALL_SERVER,
                [],
                {"HYPERCORD_DIR": _to_bash_path(install_dir), "HYPERCORD_DOMAIN": "hc.example.com;rm -rf /"},
                mock_bin,
                root,
            )
            self.assertNotEqual(bad_dom.returncode, 0)

            # 3. Happy path installs files, generates .env, creates firebase-sa.json readable by UID 10001, runs docker compose.
            ok = self._run_bash_script(
                INSTALL_SERVER,
                [],
                {"HYPERCORD_DIR": _to_bash_path(install_dir), "HYPERCORD_DOMAIN": "hc.example.com"},
                mock_bin,
                root,
            )
            self.assertEqual(ok.returncode, 0, f"stdout={ok.stdout}\nstderr={ok.stderr}")
            env_file = install_dir / ".env"
            self.assertTrue(env_file.is_file())
            self.assertIn("DOMAIN=hc.example.com", env_file.read_text(encoding="utf-8"))
            self.assertIn("HYPERCORD_IMAGE=ghcr.io/nexxrt/hypercord:v1.6.0", (install_dir / "deploy" / "image.env").read_text(encoding="utf-8"))
            self.assertEqual((install_dir / "firebase-sa.json").read_text(encoding="utf-8").strip(), "{}")
            if os.name != "nt":
                self.assertEqual(stat.S_IMODE((install_dir / "firebase-sa.json").stat().st_mode), 0o644)
                self.assertEqual(stat.S_IMODE(install_dir.stat().st_mode), 0o755)
                self.assertEqual(stat.S_IMODE(env_file.stat().st_mode), 0o600)

            # 4. Re-running MUST preserve existing .env (never clobber existing secrets!).
            sentinel = "DOMAIN=hc.example.com\nSETUP_TOKEN=PRESERVED_SENTINEL\n"
            env_file.write_text(sentinel, encoding="utf-8")
            ok2 = self._run_bash_script(
                INSTALL_SERVER,
                [],
                {"HYPERCORD_DIR": _to_bash_path(install_dir), "HYPERCORD_DOMAIN": "hc.example.com", "HYPERCORD_VERSION": "v1.6.0"},
                mock_bin,
                root,
            )
            self.assertEqual(ok2.returncode, 0, f"stderr={ok2.stderr}")
            self.assertEqual(env_file.read_text(encoding="utf-8"), sentinel)

    def test_install_client_ps1_syntax_and_security_guards(self) -> None:
        ps1_text = INSTALL_PS1.read_text(encoding="utf-8")
        # Verify Windows PowerShell 5.1 safe TLS 1.2 + conditional TLS 1.3 and strict SHA-256 check
        self.assertIn("[Net.SecurityProtocolType]::Tls12", ps1_text)
        self.assertIn("Get-FileHash", ps1_text)
        self.assertIn("SHA-256 verification FAILED", ps1_text)
        self.assertIn("Invalid repository identifier", ps1_text)

        ps = shutil.which("powershell") or shutil.which("pwsh")
        if not ps:
            return
        # Parse PowerShell AST cleanly to verify zero syntax errors!
        check_cmd = (
            f"$errs = $null; "
            f"[System.Management.Automation.Language.Parser]::ParseFile('{INSTALL_PS1}', [ref]$null, [ref]$errs) | Out-Null; "
            f"if ($errs.Count -gt 0) {{ $errs | ForEach-Object {{ Write-Error $_.Message }}; exit 1 }}"
        )
        res = subprocess.run([ps, "-NoProfile", "-Command", check_cmd], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, f"PowerShell AST parse failed: {res.stderr}")


if __name__ == "__main__":
    unittest.main()
