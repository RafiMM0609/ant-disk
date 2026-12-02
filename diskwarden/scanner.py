"""Disk, cache, and project artifact scanning utilities for DiskWarden."""

from __future__ import annotations

import os
import shutil
import subprocess
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Literal

SafetyLevel = Literal["safe", "caution"]

ARTIFACT_NAMES = {"node_modules", ".venv", "venv", "target"}


@dataclass
class CleanTarget:
    """Represents a scannable and potentially cleanable disk target."""

    id: str
    name: str
    path: str
    size_bytes: int
    category: str
    safety: SafetyLevel
    description: str
    action: Literal["delete", "command"] = "delete"
    command: list[str] | None = None

    def to_dict(self) -> dict:
        return asdict(self)


def get_dir_size_bytes(path: Path) -> int:
    """Return total disk usage in bytes for a file or directory using du -sb."""
    if not path.exists():
        return 0
    if path.is_file() or path.is_symlink():
        try:
            return path.lstat().st_size
        except OSError:
            return 0
    try:
        res = subprocess.run(
            ["du", "-sb", str(path)],
            capture_output=True,
            text=True,
            timeout=20,
            check=False,
        )
        if res.returncode == 0 and res.stdout.strip():
            return int(res.stdout.strip().split()[0])
    except (OSError, ValueError, subprocess.TimeoutExpired):
        pass
    return 0


def get_disk_overview(home: Path | None = None) -> dict:
    """Return root filesystem stats and top-level home directory breakdown."""
    home_dir = (home or Path.home()).resolve()
    usage = shutil.disk_usage("/")
    total_gb = round(usage.total / (1024**3), 2)
    used_gb = round(usage.used / (1024**3), 2)
    free_gb = round(usage.free / (1024**3), 2)
    used_pct = round((usage.used / usage.total) * 100, 1) if usage.total else 0.0

    entries = scan_directory(home_dir, home=home_dir, limit=25)
    return {
        "filesystem": {
            "mount": "/",
            "total_bytes": usage.total,
            "used_bytes": usage.used,
            "free_bytes": usage.free,
            "total_gb": total_gb,
            "used_gb": used_gb,
            "free_gb": free_gb,
            "used_percent": used_pct,
        },
        "home_path": str(home_dir),
        "top_entries": entries,
    }


def scan_directory(
    target_path: Path, home: Path | None = None, limit: int = 40
) -> list[dict]:
    """List immediate children of target_path sorted by size descending."""
    home_dir = (home or Path.home()).resolve()
    resolved = target_path.resolve()
    if resolved != home_dir and home_dir not in resolved.parents:
        raise ValueError(f"Path must be inside {home_dir}")
    if not resolved.is_dir():
        return []

    children: list[Path] = []
    try:
        with os.scandir(resolved) as it:
            for entry in it:
                children.append(Path(entry.path))
    except OSError:
        return []

    if not children:
        return []

    # Batch du -sb for speed across all immediate children
    sizes: dict[str, int] = {}
    try:
        res = subprocess.run(
            ["du", "-sb", "--", *[str(c) for c in children]],
            capture_output=True,
            text=True,
            timeout=30,
            check=False,
        )
        for line in res.stdout.splitlines():
            parts = line.split("\t", 1)
            if len(parts) == 2:
                try:
                    sizes[parts[1]] = int(parts[0])
                except ValueError:
                    pass
    except (OSError, subprocess.TimeoutExpired):
        pass

    items = []
    for child in children:
        size = sizes.get(str(child), 0)
        items.append(
            {
                "name": child.name,
                "path": str(child),
                "is_dir": child.is_dir() and not child.is_symlink(),
                "size_bytes": size,
            }
        )
    items.sort(key=lambda x: x["size_bytes"], reverse=True)
    return items[:limit]


def _add_if_nonempty(
    targets: list[CleanTarget],
    *,
    id: str,
    name: str,
    path: Path,
    category: str,
    safety: SafetyLevel,
    description: str,
    action: Literal["delete", "command"] = "delete",
    command: list[str] | None = None,
    min_bytes: int = 1024 * 1024,
) -> None:
    if not path.exists():
        return
    size = get_dir_size_bytes(path)
    if size < min_bytes:
        return
    targets.append(
        CleanTarget(
            id=id,
            name=name,
            path=str(path),
            size_bytes=size,
            category=category,
            safety=safety,
            description=description,
            action=action,
            command=command,
        )
    )


def scan_known_caches(home: Path | None = None) -> list[dict]:
    """Discover known developer caches, old runtimes, trash, and VM bloat."""
    home_dir = (home or Path.home()).resolve()
    targets: list[CleanTarget] = []

    cache_specs = [
        ("cache-uv", "uv Package Cache", home_dir / ".cache/uv", "Dev Cache", "safe", "Python uv wheel & package cache"),
        ("cache-pip", "pip Cache", home_dir / ".cache/pip", "Dev Cache", "safe", "Python pip download cache"),
        ("cache-go", "Go Build Cache", home_dir / ".cache/go-build", "Dev Cache", "safe", "Go compiler build cache"),
        ("cache-cargo", "Cargo Registry Cache", home_dir / ".cargo/registry", "Dev Cache", "safe", "Rust crate download cache (re-fetched on build)"),
        ("cache-hf", "HuggingFace Cache", home_dir / ".cache/huggingface", "AI / ML Cache", "caution", "Downloaded HuggingFace models & tokenizers"),
        ("cache-chromium", "Chromium Cache", home_dir / ".cache/chromium", "Browser Cache", "safe", "Browser cache only (keeps bookmarks/profile)"),
        ("cache-playwright", "Playwright Browsers", home_dir / ".cache/ms-playwright", "Browser Cache", "safe", "Playwright headless browser binaries"),
        ("cache-playwright-go", "Playwright-Go Browsers", home_dir / ".cache/ms-playwright-go", "Browser Cache", "safe", "Playwright-Go headless browser binaries"),
        ("cache-puppeteer", "Puppeteer Browsers", home_dir / ".cache/puppeteer", "Browser Cache", "safe", "Puppeteer headless browser binaries"),
        ("trash", "User Trash", home_dir / ".local/share/Trash", "System", "safe", "Files already moved to Trash"),
        ("docker-vms", "Docker Desktop VM Disk", home_dir / ".docker/desktop/vms", "Containers", "caution", "Docker Desktop VM image (resets all containers/images if deleted)"),
    ]
    for tid, name, path, cat, safety, desc in cache_specs:
        _add_if_nonempty(
            targets, id=tid, name=name, path=path, category=cat, safety=safety, description=desc
        )

    # pnpm store prune (command-based)
    pnpm_dir = home_dir / ".local/share/pnpm"
    if pnpm_dir.exists() and shutil.which("pnpm"):
        size = get_dir_size_bytes(pnpm_dir)
        if size >= 1024 * 1024:
            targets.append(
                CleanTarget(
                    id="pnpm-prune",
                    name="pnpm Store Prune",
                    path=str(pnpm_dir),
                    size_bytes=size,
                    category="Dev Cache",
                    safety="safe",
                    description="Prunes unreferenced packages from pnpm store",
                    action="command",
                    command=["pnpm", "store", "prune"],
                )
            )

    # Old T3 Code runtime versions (keep newest/active)
    t3_versions_dir = home_dir / ".t3/runtime/versions"
    if t3_versions_dir.is_dir():
        versions = sorted([p for p in t3_versions_dir.iterdir() if p.is_dir()])
        if len(versions) > 1:
            for old_ver in versions[:-1]:
                _add_if_nonempty(
                    targets,
                    id=f"t3-old-{old_ver.name}",
                    name=f"Old T3 Runtime ({old_ver.name})",
                    path=old_ver,
                    category="Old Runtimes",
                    safety="safe",
                    description=f"Superseded by {versions[-1].name}",
                )

    # Old *-old backup folders in $HOME
    for entry in home_dir.iterdir():
        if entry.is_dir() and entry.name.endswith("-old"):
            _add_if_nonempty(
                targets,
                id=f"old-dir-{entry.name}",
                name=f"Backup Folder ({entry.name})",
                path=entry,
                category="Backups",
                safety="caution",
                description="Directory ending in -old in home folder",
            )

    # AppImage installers in ~/Downloads
    downloads = home_dir / "Downloads"
    if downloads.is_dir():
        for entry in downloads.iterdir():
            if entry.is_file() and entry.suffix == ".AppImage":
                _add_if_nonempty(
                    targets,
                    id=f"appimage-{entry.name}",
                    name=f"AppImage ({entry.name})",
                    path=entry,
                    category="Installers",
                    safety="caution",
                    description="AppImage file in Downloads",
                )

    targets.sort(key=lambda t: t.size_bytes, reverse=True)
    return [t.to_dict() for t in targets]


def scan_project_artifacts(
    root_path: Path | None = None, home: Path | None = None, max_depth: int = 4
) -> list[dict]:
    """Find node_modules, .venv, venv, and target folders under root_path."""
    home_dir = (home or Path.home()).resolve()
    root = (root_path or (home_dir / "Koding")).resolve()
    if root != home_dir and home_dir not in root.parents:
        raise ValueError(f"Scan root must be inside {home_dir}")
    if not root.is_dir():
        return []

    found_paths: list[Path] = []
    root_depth = len(root.parts)

    for dirpath, dirnames, _ in os.walk(root, topdown=True, followlinks=False):
        current = Path(dirpath)
        depth = len(current.parts) - root_depth

        # Prune matches and avoid descending into them
        matched = [d for d in dirnames if d in ARTIFACT_NAMES]
        for m in matched:
            found_paths.append(current / m)

        if depth >= max_depth:
            dirnames[:] = []
        else:
            dirnames[:] = [
                d for d in dirnames if d not in ARTIFACT_NAMES and not d.startswith(".git")
            ]

    targets: list[CleanTarget] = []
    for p in found_paths:
        size = get_dir_size_bytes(p)
        if size < 5 * 1024 * 1024:  # Ignore tiny <5MB artifacts
            continue
        rel = p.relative_to(root)
        targets.append(
            CleanTarget(
                id=f"artifact-{abs(hash(str(p)))}",
                name=f"{rel.parent.name}/{p.name}" if rel.parent.name else p.name,
                path=str(p),
                size_bytes=size,
                category="Project Artifacts",
                safety="safe",
                description=f"Re-installable dependency folder ({p.name})",
            )
        )

    targets.sort(key=lambda t: t.size_bytes, reverse=True)
    return [t.to_dict() for t in targets]
