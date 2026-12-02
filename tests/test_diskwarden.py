"""Unit and API tests for DiskWarden."""

from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from diskwarden.cleaner import execute_cleanup, validate_target_path
from diskwarden.scanner import scan_directory, scan_project_artifacts


class DiskWardenTests(unittest.TestCase):
    def test_validate_target_path_blocks_outside_home_and_protected(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            fake_home = Path(tmp) / "home"
            fake_home.mkdir()
            protected = fake_home / "Documents"
            protected.mkdir()
            outside = Path(tmp) / "etc"
            outside.mkdir()

            with self.assertRaises(ValueError):
                validate_target_path(str(fake_home), home=fake_home)
            with self.assertRaises(ValueError):
                validate_target_path(str(protected), home=fake_home)
            with self.assertRaises(ValueError):
                validate_target_path(str(outside), home=fake_home)

            ok = fake_home / ".cache" / "pip"
            ok.mkdir(parents=True)
            self.assertEqual(validate_target_path(str(ok), home=fake_home), ok.resolve())

    def test_execute_cleanup_dry_run_and_delete(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            fake_home = Path(tmp)
            cache_dir = fake_home / ".cache" / "pip"
            cache_dir.mkdir(parents=True)
            sample = cache_dir / "wheel.bin"
            sample.write_bytes(b"x" * 2048)

            dry = execute_cleanup([{"path": str(cache_dir), "action": "delete"}], dry_run=True, home=fake_home)
            self.assertTrue(dry["dry_run"])
            self.assertEqual(dry["results"][0]["status"], "dry_run")
            self.assertTrue(cache_dir.exists())

            real = execute_cleanup([{"path": str(cache_dir), "action": "delete"}], dry_run=False, home=fake_home)
            self.assertFalse(real["dry_run"])
            self.assertEqual(real["results"][0]["status"], "cleaned")
            self.assertGreaterEqual(real["total_freed_bytes"], 2048)
            self.assertFalse(cache_dir.exists())

    def test_scan_directory_boundary(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            fake_home = Path(tmp) / "home"
            fake_home.mkdir()
            (fake_home / "a").mkdir()
            outside = Path(tmp) / "outside"
            outside.mkdir()

            entries = scan_directory(fake_home, home=fake_home)
            self.assertEqual([e["name"] for e in entries], ["a"])
            with self.assertRaises(ValueError):
                scan_directory(outside, home=fake_home)

    def test_scan_project_artifacts_finds_node_modules(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            fake_home = Path(tmp)
            proj = fake_home / "Koding" / "demo" / "node_modules"
            proj.mkdir(parents=True)
            # Write >5MB file so it passes the 5MB threshold
            (proj / "bundle.js").write_bytes(b"0" * (6 * 1024 * 1024))

            found = scan_project_artifacts(fake_home / "Koding", home=fake_home)
            self.assertEqual(len(found), 1)
            self.assertEqual(found[0]["path"], str(proj.resolve()))


if __name__ == "__main__":
    unittest.main()
