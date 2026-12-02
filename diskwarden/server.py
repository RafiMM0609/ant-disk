"""Local HTTP backend server serving the DiskWarden API and WebUI."""

from __future__ import annotations

import json
import mimetypes
import webbrowser
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from .cleaner import execute_cleanup
from .scanner import (
    get_disk_overview,
    scan_directory,
    scan_known_caches,
    scan_project_artifacts,
)

WEB_DIR = Path(__file__).resolve().parent.parent / "web"


class DiskWardenHandler(BaseHTTPRequestHandler):
    """HTTP request handler for DiskWarden API and static WebUI assets."""

    server_version = "ant-disk/0.1"

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        # Keep terminal clean unless debugging
        pass

    def _send_json(self, payload: dict | list, status: int = HTTPStatus.OK) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _serve_static(self, rel_path: str) -> None:
        safe_rel = rel_path.lstrip("/") or "index.html"
        file_path = (WEB_DIR / safe_rel).resolve()
        if WEB_DIR not in file_path.parents or not file_path.is_file():
            self._send_json({"error": "Not found"}, status=HTTPStatus.NOT_FOUND)
            return

        content_type, _ = mimetypes.guess_type(str(file_path))
        data = file_path.read_bytes()
        self.send_response(HTTPStatus.OK)
        self.send_header("Content-Type", content_type or "application/octet-stream")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        path = parsed.path
        query = parse_qs(parsed.query)

        try:
            if path == "/api/overview":
                self._send_json(get_disk_overview())
            elif path == "/api/scan/caches":
                self._send_json({"items": scan_known_caches()})
            elif path == "/api/scan/artifacts":
                root = query.get("root", [str(Path.home() / "Koding")])[0]
                self._send_json({"root": root, "items": scan_project_artifacts(Path(root))})
            elif path == "/api/scan/dir":
                target = query.get("path", [str(Path.home())])[0]
                self._send_json({"path": target, "items": scan_directory(Path(target))})
            elif path == "/" or not path.startswith("/api/"):
                self._serve_static(path)
            else:
                self._send_json({"error": "Unknown endpoint"}, status=HTTPStatus.NOT_FOUND)
        except ValueError as exc:
            self._send_json({"error": str(exc)}, status=HTTPStatus.BAD_REQUEST)
        except Exception as exc:  # noqa: BLE001
            self._send_json({"error": str(exc)}, status=HTTPStatus.INTERNAL_SERVER_ERROR)

    def do_POST(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        if parsed.path != "/api/clean":
            self._send_json({"error": "Unknown endpoint"}, status=HTTPStatus.NOT_FOUND)
            return

        try:
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(length) if length > 0 else b"{}"
            payload = json.loads(raw.decode("utf-8"))
            targets = payload.get("targets", [])
            dry_run = bool(payload.get("dryRun", True))
            if not isinstance(targets, list):
                raise ValueError("'targets' must be a list")
            result = execute_cleanup(targets, dry_run=dry_run)
            self._send_json(result)
        except (ValueError, json.JSONDecodeError) as exc:
            self._send_json({"error": str(exc)}, status=HTTPStatus.BAD_REQUEST)
        except Exception as exc:  # noqa: BLE001
            self._send_json({"error": str(exc)}, status=HTTPStatus.INTERNAL_SERVER_ERROR)


def run_server(host: str = "127.0.0.1", port: int = 3847, open_browser: bool = True) -> None:
    """Start the local DiskWarden ThreadingHTTPServer."""
    server = ThreadingHTTPServer((host, port), DiskWardenHandler)
    url = f"http://{host}:{port}"
    print(f"ant-disk server running at {url} (Ctrl+C to stop)")
    if open_browser:
        webbrowser.open(url)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nShutting down ant-disk server.")
    finally:
        server.server_close()
