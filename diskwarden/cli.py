"""CLI entrypoint for DiskWarden (serve, scan, clean)."""

from __future__ import annotations

import argparse
from pathlib import Path

from .cleaner import execute_cleanup
from .scanner import get_disk_overview, scan_known_caches, scan_project_artifacts
from .server import run_server


def _fmt_size(num_bytes: int) -> str:
    value = float(num_bytes)
    for unit in ("B", "KB", "MB", "GB", "TB"):
        if value < 1024.0 or unit == "TB":
            return f"{value:.1f} {unit}"
        value /= 1024.0
    return f"{num_bytes} B"


def cmd_scan(args: argparse.Namespace) -> int:
    overview = get_disk_overview()
    fs = overview["filesystem"]
    print(
        f"Disk /: {fs['used_gb']} GB / {fs['total_gb']} GB "
        f"({fs['used_percent']}% used, {fs['free_gb']} GB free)\n"
    )

    print("Top entries in $HOME:")
    for item in overview["top_entries"][:12]:
        print(f"  {_fmt_size(item['size_bytes']):>9}  {item['path']}")

    caches = scan_known_caches()
    print(f"\nCleanable caches & runtimes ({len(caches)} found):")
    for item in caches:
        print(f"  [{item['safety']:7}] {_fmt_size(item['size_bytes']):>9}  {item['name']} ({item['path']})")

    root = Path(args.root).expanduser()
    if root.exists():
        artifacts = scan_project_artifacts(root)
        print(f"\nProject artifacts under {root} ({len(artifacts)} found):")
        for item in artifacts[:15]:
            print(f"  {_fmt_size(item['size_bytes']):>9}  {item['path']}")
    return 0


def cmd_clean(args: argparse.Namespace) -> int:
    caches = scan_known_caches()
    selected = [c for c in caches if c["safety"] == "safe"]
    if args.include_artifacts:
        root = Path(args.root).expanduser()
        if root.exists():
            selected.extend(scan_project_artifacts(root))

    if not selected:
        print("No safe cleanable targets found.")
        return 0

    dry_run = not args.yes
    total = sum(c["size_bytes"] for c in selected)
    print(f"{'[DRY-RUN] ' if dry_run else ''}Targets: {len(selected)} (~{_fmt_size(total)})")
    for item in selected:
        print(f"  - {_fmt_size(item['size_bytes']):>9}  {item['path']}")

    if dry_run:
        print("\nRe-run with --yes to actually delete these safe targets.")
        return 0

    result = execute_cleanup(selected, dry_run=False)
    print(f"\nFreed: {_fmt_size(result['total_freed_bytes'])}")
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="ant-disk",
        description="Local storage scanner & safe developer cleanup tool (CLI + WebUI).",
    )
    sub = parser.add_subparsers(dest="command")

    serve_p = sub.add_parser("serve", help="Start local backend server and WebUI (default)")
    serve_p.add_argument("--host", default="127.0.0.1", help="Bind host (default: 127.0.0.1)")
    serve_p.add_argument("--port", type=int, default=3847, help="Bind port (default: 3847)")
    serve_p.add_argument("--no-browser", action="store_true", help="Do not open browser automatically")

    scan_p = sub.add_parser("scan", help="Scan disk usage, caches, and project artifacts")
    scan_p.add_argument("--root", default=str(Path.home() / "Koding"), help="Workspace root for artifact scan")

    clean_p = sub.add_parser("clean", help="Clean safe developer caches (dry-run by default)")
    clean_p.add_argument("--yes", "-y", action="store_true", help="Execute deletion instead of dry-run")
    clean_p.add_argument("--include-artifacts", action="store_true", help="Also clean project node_modules/.venv/target")
    clean_p.add_argument("--root", default=str(Path.home() / "Koding"), help="Workspace root for artifact scan")

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)

    if args.command in (None, "serve"):
        host = getattr(args, "host", "127.0.0.1")
        port = getattr(args, "port", 3847)
        no_browser = getattr(args, "no_browser", False)
        run_server(host=host, port=port, open_browser=not no_browser)
        return 0
    if args.command == "scan":
        return cmd_scan(args)
    if args.command == "clean":
        return cmd_clean(args)
    parser.print_help()
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
