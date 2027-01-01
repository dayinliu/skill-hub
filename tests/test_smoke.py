"""Unit and local HTTP tests. No production access or third-party packages."""
from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Thread
import unittest

from smoke import CheckError, LIST, check_catalog, smoke


class CatalogTest(unittest.TestCase):
    def test_empty_and_populated(self):
        for items in (None, []):
            self.assertEqual(check_catalog({"total": 0, "items": items}), 0)
        self.assertEqual(check_catalog({"total": 9, "items": [{"visibility": "public"}]}), 9)

    def test_malformed_and_private(self):
        for data in ({}, {"total": 0}, {"total": False, "items": []},
                     {"total": 1, "items": []}, {"total": 1, "items": [{"visibility": "private"}]}):
            with self.subTest(data=data), self.assertRaises(CheckError):
                check_catalog(data)


HOME = b"""<title>skill-hub</title><script type="module" src="/assets/index-x.js"></script>
<link rel="stylesheet" href="/assets/index-y.css">"""
ROUTES = {
    "/": (200, "text/html", HOME),
    "/assets/index-x.js": (200, "text/javascript", b"console.log(1)"),
    "/assets/index-y.css": (200, "text/css", b"body{}"),
    "/api/v1/healthz": (200, "application/json", b'{"status":"ok"}'),
    LIST: (200, "application/json", b'{"total":0,"items":null}'),
    "/api/v1/my/skills": (401, "application/json", b"{}"),
    "/api/v1/admin/stats": (401, "application/json", b"{}"),
    "/.env": (404, "text/plain", b""),
    "/.git/config": (403, "text/plain", b""),
    "/data/app.db": (404, "text/plain", b""),
}


class Site(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.server.calls.append((self.command, self.path))
        status, mime, body = self.server.routes.get(self.path, (500, "text/plain", b""))
        self.send_response(status)
        self.send_header("Content-Type", mime)
        if status == 302:
            self.send_header("Location", "/")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    do_HEAD = do_GET


class DeploymentTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = HTTPServer(("127.0.0.1", 0), Site)
        cls.origin = "http://127.0.0.1:%d" % cls.server.server_port
        thread = Thread(target=cls.server.serve_forever, daemon=True)
        thread.start()
        cls.addClassCleanup(cls.server.server_close)
        cls.addClassCleanup(cls.server.shutdown)

    def setUp(self):
        self.server.calls = []
        self.server.routes = ROUTES.copy()

    def test_read_only(self):
        self.assertEqual(smoke(self.origin), 0)
        self.assertEqual(self.server.calls, [
            ("HEAD" if path.startswith(("/.", "/data")) else "GET", path)
            for path in ROUTES
        ])

    def test_rejects_invalid_responses(self):
        for path, response in (
            ("/", (200, "text/html", b"<title>blog</title>")),
            ("/", (200, "text/html", HOME.replace(b"/assets/index-x.js", b"//other.invalid/app.js"))),
            ("/assets/index-x.js", (200, "text/html", HOME)),
            ("/assets/index-y.css", (404, "text/plain", b"missing")),
            ("/api/v1/healthz", (200, "application/json", b'{"status":"down"}')),
            (LIST, (502, "text/plain", b"error")),
            ("/api/v1/admin/stats", (200, "application/json", b"{}")),
            ("/data/app.db", (200, "text/plain", b"")),
        ):
            with self.subTest(path=path), self.assertRaises(CheckError):
                self.server.routes = {**ROUTES, path: response}
                smoke(self.origin)

    def test_redirect_not_followed(self):
        self.server.routes["/"] = (302, "text/html", b"")
        with self.assertRaises(CheckError):
            smoke(self.origin)
        self.assertEqual(self.server.calls, [("GET", "/")])
