"""Safe cleanup execution engine with path boundary guardrails."""

from __future__ import annotations

import shutil
import subprocess
from pathlib import Path

from .scanner import get_dir_size_bytes, get_disk_overview

PROTECTED_TOP_LEVEL = {
    ".ssh",
    ".gnupg",
    ".config",
    ".local",
    ".gemini",
    ".mozilla",
    "Documents",
    "Koding",
    "Downloads",
    "Videos",
    "Pictures",
    "Desktop",
}


def validate_target_path(raw_path: str, home: Path | None = None) -> Path:
    """Ensure a target path is strictly inside $HOME and not a protected root."""
    home_dir = (home or Path.home()).resolve()
    target = Path(raw_path).resolve()

    if target == home_dir:
        raise ValueError("Refusing to delete home directory itself.")
    if home_dir not in target.parents:
        raise ValueError(f"Refusing to delete path outside {home_dir}: {target}")
    if target.parent == home_dir and target.name in PROTECTED_TOP_LEVEL:
        raise ValueError(f"Refusing to delete protected directory: {target}")
    return target


def execute_cleanup(
    items: list[dict], dry_run: bool = True, home: Path | None = None
) -> dict:
    """Delete files/dirs or run safe prune commands for requested targets."""
    home_dir = (home or Path.home()).resolve()
    results = []
    total_freed = 0

    for item in items:
        raw_path = item.get("path", "")
        action = item.get("action", "delete")
        command = item.get("command")

        try:
            target = validate_target_path(raw_path, home=home_dir)
        except ValueError as exc:
            results.append({"path": raw_path, "status": "blocked", "error": str(exc), "freed_bytes": 0})
            continue

        if not target.exists():
            results.append({"path": str(target), "status": "skipped", "error": "Not found", "freed_bytes": 0})
            continue

        before_size = get_dir_size_bytes(target)
        if dry_run:
            results.append(
                {
                    "path": str(target),
                    "status": "dry_run",
                    "freed_bytes": before_size if action == "delete" else 0,
                }
            )
            continue

        try:
            if action == "command" and isinstance(command, list) and command:
                proc = subprocess.run(command, capture_output=True, text=True, timeout=60, check=False)
                after_size = get_dir_size_bytes(target)
                freed = max(0, before_size - after_size)
                total_freed += freed
                results.append(
                    {
                        "path": str(target),
                        "status": "cleaned" if proc.returncode == 0 else "error",
                        "freed_bytes": freed,
                        "output": (proc.stdout or proc.stderr).strip(),
                    }
                )
            else:
                if target.is_dir() and not target.is_symlink():
                    shutil.rmtree(target)
                else:
                    target.unlink()
                total_freed += before_size
                results.append(
                    {
                        "path": str(target),
                        "status": "cleaned",
                        "freed_bytes": before_size,
                    }
                )
        except Exception as exc:  # noqa: BLE001
            results.append({"path": str(target), "status": "error", "error": str(exc), "freed_bytes": 0})

    return {
        "dry_run": dry_run,
        "total_freed_bytes": total_freed,
        "results": results,
        "overview": get_disk_overview(home=home_dir),
    }
