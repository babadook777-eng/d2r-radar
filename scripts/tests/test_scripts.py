#!/usr/bin/env python3
"""Tests for PowerShell release packaging and live acceptance harness scripts.

Run from repo root:
    python scripts/tests/test_scripts.py
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import socket
import struct
import subprocess
import tempfile
import time
import unittest
import urllib.error
import urllib.request
import zipfile

REPO_ROOT = Path(__file__).resolve().parents[2]
PKG_SCRIPT = REPO_ROOT / "scripts" / "package-release.ps1"
LIVE_SCRIPT = REPO_ROOT / "scripts" / "live-acceptance.ps1"
LIVE_OFFLINE_TEST = REPO_ROOT / "scripts" / "tests" / "live-acceptance-offline.ps1"
POWERSHELL = shutil.which("powershell") or shutil.which("powershell.exe")


def ps_file(script: Path, *args: str, timeout: int = 120) -> subprocess.CompletedProcess[str]:
    if not POWERSHELL:
        raise unittest.SkipTest("Windows PowerShell is unavailable")
    cmd = [
        POWERSHELL,
        "-NoProfile",
        "-ExecutionPolicy",
        "Bypass",
        "-File",
        str(script),
        *args,
    ]
    return subprocess.run(cmd, capture_output=True, encoding="utf-8", errors="replace", timeout=timeout)


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def windows_resource_type_ids(path: Path) -> set[int]:
    """Return root resource type IDs from a PE32+ image using only stdlib."""
    data = path.read_bytes()
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[pe:pe + 4] != b"PE\0\0":
        raise AssertionError("not a PE image")
    section_count = struct.unpack_from("<H", data, pe + 6)[0]
    optional_size = struct.unpack_from("<H", data, pe + 20)[0]
    optional = pe + 24
    if struct.unpack_from("<H", data, optional)[0] != 0x20B:
        raise AssertionError("expected PE32+")
    resource_rva = struct.unpack_from("<I", data, optional + 112 + 2 * 8)[0]
    if resource_rva == 0:
        return set()
    sections = optional + optional_size
    resource_raw = None
    for i in range(section_count):
        off = sections + i * 40
        virtual_size, virtual_address, raw_size, raw = struct.unpack_from("<IIII", data, off + 8)
        if virtual_address <= resource_rva < virtual_address + max(virtual_size, raw_size):
            resource_raw = raw + resource_rva - virtual_address
            break
    if resource_raw is None:
        raise AssertionError("resource RVA is outside PE sections")
    named, numeric = struct.unpack_from("<HH", data, resource_raw + 12)
    ids = set()
    for i in range(named + numeric):
        name_or_id = struct.unpack_from("<I", data, resource_raw + 16 + i * 8)[0]
        if name_or_id & 0x80000000 == 0:
            ids.add(name_or_id)
    return ids


@unittest.skipIf(POWERSHELL is None, "requires Windows PowerShell")
class PackageReleaseTests(unittest.TestCase):
    def test_release_layout_hashes_metadata_and_repeatability(self) -> None:
        with tempfile.TemporaryDirectory(prefix="d2rradar-pkg-test-") as td:
            tmp = Path(td)
            out1 = tmp / "out1"
            out2 = tmp / "out2"
            common = ["-Version", "1.2.3-test.1", "-Commit", "0123456789abcdef"]
            r1 = ps_file(PKG_SCRIPT, *common, "-OutputDir", str(out1))
            self.assertEqual(r1.returncode, 0, f"{r1.stdout}\n{r1.stderr}")
            r2 = ps_file(PKG_SCRIPT, *common, "-OutputDir", str(out2))
            self.assertEqual(r2.returncode, 0, f"{r2.stdout}\n{r2.stderr}")

            base = "d2rradar_1.2.3-test.1_windows_amd64"
            stage1 = out1 / base
            stage2 = out2 / base
            zip1 = out1 / f"{base}.zip"
            zip2 = out2 / f"{base}.zip"
            for p in (zip1, zip2, out1 / f"{base}.zip.sha256"):
                self.assertTrue(p.is_file(), f"missing {p}")

            for rel in (
                "d2rradar.exe",
                "runtime/3.4.95041.runtime.json",
                "runtime/3.4.95032.runtime.json",
                "catalog/3.4.95041.catalog.json",
                "catalog/3.4.95032.catalog.json",
                "schema/schema.json",
                "profiles/3.4.95041.runtime.json",
                "profiles/3.4.95041.catalog.json",
                "profiles/3.4.95032.runtime.json",
                "profiles/3.4.95032.catalog.json",
                "profiles/schema.json",
                "docs/API.md",
                "scripts/README.md",
                "LICENSE",
                "SHA256SUMS",
                "version.json",
            ):
                self.assertTrue((stage1 / rel).is_file(), f"missing package file {rel}")

            resource_ids = windows_resource_type_ids(stage1 / "d2rradar.exe")
            self.assertIn(3, resource_ids, "RT_ICON is missing from the packaged executable")
            self.assertIn(14, resource_ids, "RT_GROUP_ICON is missing from the packaged executable")

            meta_text = (stage1 / "version.json").read_text(encoding="utf-8")
            meta = json.loads(meta_text)
            self.assertEqual(meta["version"], "1.2.3-test.1")
            self.assertEqual(meta["commit"], "0123456789abcdef")
            self.assertEqual(meta["goos"], "windows")
            self.assertEqual(meta["goarch"], "amd64")
            for forbidden in (str(tmp), str(REPO_ROOT), "Users\\", "Users/"):
                self.assertNotIn(forbidden, meta_text)

            sums_lines = (stage1 / "SHA256SUMS").read_text(encoding="utf-8").splitlines()
            parsed: list[tuple[str, str]] = []
            for line in sums_lines:
                m = re.fullmatch(r"([0-9a-f]{64})  (.+)", line)
                self.assertIsNotNone(m, f"bad SHA256SUMS line: {line!r}")
                assert m is not None
                digest, rel = m.groups()
                self.assertNotIn("\\", rel)
                self.assertFalse(rel.startswith("/") or ":" in rel)
                parsed.append((digest, rel))
            rel_paths = [rel for _, rel in parsed]
            self.assertEqual(rel_paths, sorted(rel_paths), "SHA256SUMS must be sorted")
            self.assertEqual(len(rel_paths), len(set(rel_paths)), "duplicate paths in SHA256SUMS")
            disk_files = sorted(
                p.relative_to(stage1).as_posix()
                for p in stage1.rglob("*")
                if p.is_file() and p.name != "SHA256SUMS"
            )
            self.assertEqual(rel_paths, disk_files)
            for digest, rel in parsed:
                self.assertEqual(sha256_file(stage1 / rel), digest, f"hash mismatch for {rel}")

            # Repeatable build + deterministic zip.
            self.assertEqual(sha256_file(stage1 / "d2rradar.exe"), sha256_file(stage2 / "d2rradar.exe"))
            self.assertEqual(sha256_file(zip1), sha256_file(zip2))
            sidecar = (out1 / f"{base}.zip.sha256").read_text(encoding="utf-8").strip().split()[0]
            self.assertEqual(sidecar.lower(), sha256_file(zip1))

            with zipfile.ZipFile(zip1) as zf:
                names = sorted(n for n in zf.namelist() if not n.endswith("/"))
                expected = sorted(f"{base}/{rel}" for rel in disk_files + ["SHA256SUMS"])
                self.assertEqual(names, expected)
                self.assertIn(f"{base}/SHA256SUMS", zf.namelist())
                # docs/SOURCES.md links ../scripts/README.md relative to docs/.
                self.assertIn(f"{base}/scripts/README.md", names)
                self.assertEqual(
                    zf.read(f"{base}/scripts/README.md"),
                    (REPO_ROOT / "scripts" / "README.md").read_bytes(),
                )

            # Staged exe starts from package cwd with default profile/catalog paths.
            with socket.socket() as s:
                s.bind(("127.0.0.1", 0))
                port = s.getsockname()[1]
            proc = subprocess.Popen(
                # Unlikely-to-exist uint32 PID prevents attaching to a live game process on a developer machine.
                [str(stage1 / "d2rradar.exe"), "-listen", f"127.0.0.1:{port}", "-pid", "4294967294"],
                cwd=str(stage1),
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            try:
                base_url = f"http://127.0.0.1:{port}"
                deadline = time.time() + 15
                while True:
                    try:
                        with urllib.request.urlopen(base_url + "/health", timeout=2) as resp:
                            self.assertEqual(resp.status, 200)
                            health = json.loads(resp.read().decode("utf-8"))
                            break
                    except (urllib.error.URLError, TimeoutError):
                        if time.time() > deadline:
                            raise
                        time.sleep(0.1)
                self.assertEqual(health["build"], "3.4.95041")
                self.assertEqual(health["status"], "degraded")
                with self.assertRaises(urllib.error.HTTPError) as cm:
                    urllib.request.urlopen(base_url + "/api/v1/snapshot", timeout=2)
                self.assertEqual(cm.exception.code, 503)
                err_body = json.loads(cm.exception.read().decode("utf-8"))
                self.assertEqual(err_body["error"]["code"], "snapshot_unavailable")
                cm.exception.close()
            finally:
                proc.terminate()
                proc.wait(timeout=10)
                if proc.stdout:
                    proc.stdout.close()
                if proc.stderr:
                    proc.stderr.close()

    def test_invalid_version_rejected(self) -> None:
        with tempfile.TemporaryDirectory(prefix="d2rradar-pkg-bad-") as td:
            r = ps_file(PKG_SCRIPT, "-Version", "../evil", "-OutputDir", td)
            self.assertNotEqual(r.returncode, 0)

    def test_failed_rebuild_preserves_matching_pair_and_cleans_temp_files(self) -> None:
        with tempfile.TemporaryDirectory(prefix="d2rradar-pkg-fail-") as td:
            tmp = Path(td)
            out = tmp / "out"
            common = ["-Version", "1.2.3-test.2", "-Commit", "0123456789abcdef"]
            r1 = ps_file(PKG_SCRIPT, *common, "-OutputDir", str(out))
            self.assertEqual(r1.returncode, 0, f"{r1.stdout}\n{r1.stderr}")
            base = "d2rradar_1.2.3-test.2_windows_amd64"
            zip_path = out / f"{base}.zip"
            sidecar_path = out / f"{base}.zip.sha256"
            old_zip = zip_path.read_bytes()
            old_sidecar = sidecar_path.read_bytes()

            fake_go = tmp / "fake-go.cmd"
            fake_go.write_text(
                "@echo off\r\n"
                'if "%1"=="version" (\r\n'
                "  echo go version go1.25.0 windows/amd64\r\n"
                "  exit /b 0\r\n"
                ")\r\n"
                "echo simulated build failure 1>&2\r\n"
                "exit /b 7\r\n",
                encoding="utf-8",
            )
            r2 = ps_file(PKG_SCRIPT, *common, "-OutputDir", str(out), "-GoBinary", str(fake_go))
            self.assertNotEqual(r2.returncode, 0)
            # Existing published pair must either remain intact or both be absent (never stale sidecar).
            self.assertEqual(zip_path.read_bytes() if zip_path.exists() else None, old_zip)
            self.assertEqual(
                sidecar_path.read_bytes() if sidecar_path.exists() else None, old_sidecar
            )
            self.assertEqual(sidecar_path.read_text(encoding="utf-8").split()[0], sha256_file(zip_path))
            leftovers = [p.name for p in out.iterdir() if p.name not in {base, zip_path.name, sidecar_path.name}]
            self.assertEqual(leftovers, [])


@unittest.skipIf(POWERSHELL is None, "requires Windows PowerShell")
class LiveAcceptanceScriptTests(unittest.TestCase):
    def test_requires_opt_in_and_explicit_pid_and_character(self) -> None:
        # Missing -ConfirmLive opt-in switch.
        r = ps_file(LIVE_SCRIPT, "-ProcessId", str(os.getpid()), "-Character", "Tester")
        self.assertNotEqual(r.returncode, 0)
        # Missing character.
        r = ps_file(LIVE_SCRIPT, "-ConfirmLive", "-ProcessId", str(os.getpid()))
        self.assertNotEqual(r.returncode, 0)
        # Non-positive PID.
        r = ps_file(LIVE_SCRIPT, "-ConfirmLive", "-ProcessId", "0", "-Character", "Tester")
        self.assertNotEqual(r.returncode, 0)

    def test_dry_run_is_read_only_and_never_kills_target(self) -> None:
        script_text = LIVE_SCRIPT.read_text(encoding="utf-8")
        self.assertNotIn("taskkill", script_text.lower())
        self.assertNotRegex(script_text, r"Stop-Process[^\n]*\$ProcessId\b")
        self.assertNotRegex(script_text, r"Stop-Process[^\n]*\$target", )

        r = ps_file(
            LIVE_SCRIPT,
            "-ConfirmLive",
            "-ProcessId",
            str(os.getpid()),
            "-Character",
            "DryRunHero",
            "-DryRun",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn(str(os.getpid()), r.stdout)
        self.assertIn("DryRunHero", r.stdout)
        self.assertIn("READ-ONLY", r.stdout.upper())

    def test_offline_mocked_scenario_unit_tests(self) -> None:
        r = ps_file(LIVE_OFFLINE_TEST, str(LIVE_SCRIPT))
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("OFFLINE UNIT PASS:", r.stdout)

    def test_dry_run_new_scenarios_and_opt_in(self) -> None:
        base = ["-ConfirmLive", "-DryRun", "-TimeoutSec", "10"]
        # Explicit PID list (comma-separated so -File binding works in PS 5.1 and 7).
        r = ps_file(
            LIVE_SCRIPT, *base, "-Scenario", "multi-pid",
            "-ProcessIds", f"{os.getpid()},{os.getppid()}",
            "-ExpectedCharacters", "SteamHero,BnetHero",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("multi-pid", r.stdout)
        self.assertIn("READ-ONLY", r.stdout.upper())

        # Steam -> Battle.net -> Steam cycle.
        r = ps_file(
            LIVE_SCRIPT, *base, "-Scenario", "steam-bnet-steam",
            "-SteamPid", str(os.getpid()), "-BattleNetPid", str(os.getppid()),
            "-SteamCharacter", "SteamHero", "-BattleNetCharacter", "BnetHero",
            "-RequireSessions",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("steam-bnet-steam", r.stdout)
        self.assertIn("/api/v1/sessions", r.stdout)

        # Lobby/game transition sequence.
        r = ps_file(
            LIVE_SCRIPT, *base, "-Scenario", "lobby-game",
            "-ProcessId", str(os.getpid()), "-Character", "SteamHero",
            "-ExpectedPhases", "game,lobby,game",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("game,lobby,game", r.stdout)

        # Future GET /api/v1/sessions assertion on one target, expecting both PIDs.
        r = ps_file(
            LIVE_SCRIPT, *base, "-Scenario", "sessions",
            "-ProcessId", str(os.getpid()), "-Character", "SteamHero",
            "-ExpectedSessionPids", f"{os.getpid()},{os.getppid()}",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("/api/v1/sessions", r.stdout)

        # error-code scenario may target an explicit non-running PID (process_not_found).
        r = ps_file(
            LIVE_SCRIPT, *base, "-Scenario", "error-code",
            "-ProcessId", "2147483646",
            "-ExpectedLastErrorCode", "process_not_found",
        )
        self.assertEqual(r.returncode, 0, f"{r.stdout}\n{r.stderr}")
        self.assertIn("process_not_found", r.stdout)

    def test_scenario_safety_and_parameter_gates_fail_closed(self) -> None:
        # New scenarios still require ConfirmLive/env opt-in.
        r = ps_file(LIVE_SCRIPT, "-Scenario", "sessions", "-ProcessId", str(os.getpid()))
        self.assertNotEqual(r.returncode, 0)
        # Non-loopback listen is rejected even with ConfirmLive and -DryRun.
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "lobby-game",
            "-ProcessId", str(os.getpid()), "-Character", "SteamHero",
            "-Listen", "0.0.0.0:18765",
        )
        self.assertNotEqual(r.returncode, 0)
        # error-code requires one of the five safe ExpectedLastErrorCode values.
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "error-code",
            "-ProcessId", "2147483646",
        )
        self.assertNotEqual(r.returncode, 0)
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "error-code",
            "-ProcessId", "2147483646", "-ExpectedLastErrorCode", "raw_crash_details",
        )
        self.assertNotEqual(r.returncode, 0)
        # multi-pid rejects non-positive, duplicate or single-entry lists.
        for pids in ("1234,0", "1234,1234", "1234", "1234,abc"):
            r = ps_file(
                LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "multi-pid",
                "-ProcessIds", pids, "-ExpectedCharacters", "A,B",
            )
            self.assertNotEqual(r.returncode, 0, f"pids {pids} should fail")
        # steam-bnet-steam rejects missing Battle.net character when no fallback given,
        # and identical Steam/Battle.net PIDs.
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "steam-bnet-steam",
            "-SteamPid", str(os.getpid()), "-BattleNetPid", str(os.getppid()),
            "-SteamCharacter", "SteamHero",
        )
        self.assertNotEqual(r.returncode, 0)
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "steam-bnet-steam",
            "-SteamPid", str(os.getpid()), "-BattleNetPid", str(os.getpid()),
            "-SteamCharacter", "A", "-BattleNetCharacter", "B",
        )
        self.assertNotEqual(r.returncode, 0)
        # lobby-game rejects unknown phases.
        r = ps_file(
            LIVE_SCRIPT, "-ConfirmLive", "-DryRun", "-Scenario", "lobby-game",
            "-ProcessId", str(os.getpid()), "-Character", "A", "-ExpectedPhases", "menu,game",
        )
        self.assertNotEqual(r.returncode, 0)

    def test_script_remains_target_read_only_and_ascii(self) -> None:
        raw = LIVE_SCRIPT.read_bytes()
        self.assertTrue(all(b < 128 for b in raw), "live-acceptance.ps1 should stay pure ASCII for PS 5.1")
        text = raw.decode("ascii")
        self.assertNotIn("taskkill", text.lower())
        self.assertNotRegex(text, r"Stop-Process[^\n]*\$ProcessId\b")
        self.assertNotRegex(text, r"Stop-Process[^\n]*\$(Target|Steam|BattleNet)")

        go_files = subprocess.run(
            ["git", "status", "--porcelain", "--", "*.go"],
            cwd=str(REPO_ROOT), capture_output=True, text=True, check=True,
        ).stdout.strip()
        self.assertEqual(go_files, "", "live scenario work must not modify Go files")


if __name__ == "__main__":
    unittest.main(verbosity=2)
