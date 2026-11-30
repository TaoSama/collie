#!/usr/bin/env python3
"""Serve the real Collie UI with the existing public demo's simulated API."""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import mimetypes
from pathlib import Path
import re
from urllib.error import HTTPError, URLError
from urllib.parse import quote, unquote, urlsplit
from urllib.request import ProxyHandler, build_opener


ROOT = Path(__file__).resolve().parent.parent
WEB = ROOT / "web"
SCRIPT_ANCHOR = '<script src="/app.js"></script>'
SCRIPTS = (
    "/top5-fixtures.js", "/top5-demo.js", "/top5-attention.js",
    "/top5-review.js", "/top5-recovery.js",
)
STYLES = ("/top5-attention.css", "/top5-review.css", "/top5-recovery.css")
DEMO_ASSETS = {
    "/top5-demo.js": ROOT / "scripts/demo/demo.js",
    "/bench-pagination.html": ROOT / "scripts/demo/bench-pagination.html",
    "/demo-qr.png": ROOT / "scripts/demo/demo-qr.png",
}
SAFE_PATH = re.compile(r"/(?:[\w.-]+/)*[\w.-]+", re.ASCII)
STATIC_TYPES = {".js", ".css", ".svg", ".png", ".webp", ".woff2", ".ttf", ".txt", ".html"}


class PreviewHandler(BaseHTTPRequestHandler):
    hub_url: str
    upstream = build_opener(ProxyHandler({}))

    def preview_html(self):
        with self.upstream.open(self.hub_url + "/", timeout=5) as response:
            html = response.read().decode("utf-8")
        if html.count(SCRIPT_ANCHOR) != 1:
            raise ValueError("Cannot find the Collie script entry point")
        scripts = "".join(f'<script src="{path}"></script>\n' for path in SCRIPTS)
        styles = "".join(f'<link rel="stylesheet" href="{path}">\n' for path in STYLES)
        html = html.replace(SCRIPT_ANCHOR, scripts + SCRIPT_ANCHOR)
        html = html.replace("</head>", styles + "</head>", 1)
        html = re.sub(r'^.*rel="manifest".*$', "", html, flags=re.M)
        return html.replace("<title>Collie</title>", "<title>Collie · 交互草稿（模拟数据）</title>", 1).encode()

    def reply(self, payload, content_type, upstream_headers=None):
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Length", str(len(payload)))
        if upstream_headers is not None:
            for name in ("Content-Security-Policy", "X-Frame-Options"):
                if name in upstream_headers:
                    self.send_header(name, upstream_headers[name])
        self.end_headers()
        if self.command == "GET":
            self.wfile.write(payload)

    def do_GET(self):
        path = unquote(urlsplit(self.path).path)
        try:
            if path == "/":
                self.reply(self.preview_html(), "text/html; charset=utf-8")
                return
            if (not SAFE_PATH.fullmatch(path) or any(part in (".", "..") for part in path.split("/"))
                    or path.startswith("/api/") or path == "/sw.js"):
                self.send_error(404)
                return
            local = DEMO_ASSETS.get(path)
            if local is None and path.startswith("/img/"):
                local = ROOT / "docs/img" / Path(path).name
            if local is None and path.startswith("/ext-icons/"):
                icon = Path(path).name
                extension = ROOT / "extensions" / Path(icon).stem
                local = ROOT / "scripts/demo" / icon if icon == "github.svg" else extension / ("icon" + Path(icon).suffix)
            if local is not None or path == "/app.js" or path.startswith("/top5-"):
                local = local or WEB / Path(path).name
                if local.suffix not in STATIC_TYPES or not local.is_file():
                    self.send_error(404)
                    return
                self.reply(local.read_bytes(), mimetypes.guess_type(local)[0] or "application/octet-stream")
                return
            asset = WEB / path.removeprefix("/")
            if asset.suffix not in STATIC_TYPES or not asset.is_file():
                self.send_error(404)
                return
            with self.upstream.open(self.hub_url + quote(path, safe="/"), timeout=5) as response:
                self.reply(response.read(), response.headers["Content-Type"], response.headers)
        except HTTPError as error:
            self.send_error(error.code, error.reason)
        except (OSError, URLError, ValueError) as error:
            self.log_error("%s", error)
            self.send_error(502, "Could not load Collie preview")

    do_HEAD = do_GET


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--hub-port", type=int, required=True)
    args = parser.parse_args()
    PreviewHandler.hub_url = f"http://127.0.0.1:{args.hub_port}"
    with ThreadingHTTPServer(("127.0.0.1", args.port), PreviewHandler) as server:
        server.serve_forever()


if __name__ == "__main__":
    main()
