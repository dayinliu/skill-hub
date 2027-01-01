"""Read-only deployment check. Run python3 tests/smoke.py [origin]."""
import argparse
import json
import re
import sys
from html.parser import HTMLParser
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

DEFAULT = "https://skillhub.dylnn.online"
LIST = "/api/v1/skills?page=1&size=1"


class CheckError(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Entry(HTMLParser):
    def __init__(self):
        super().__init__()
        self.assets = {}

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == "script" and attrs.get("type") == "module":
            self.assets["js"] = attrs.get("src") or ""
        if tag == "link" and attrs.get("rel") == "stylesheet":
            self.assets["css"] = attrs.get("href") or ""


def check_catalog(data):
    total = data.get("total")
    if type(total) is not int or total < 0 or "items" not in data:
        raise CheckError("Invalid catalog response")
    items = data["items"]
    # An empty Go slice can be represented as null or [].
    if not total and items in (None, []):
        return 0
    if not (isinstance(items, list) and len(items) == 1 and total > 0
            and isinstance(items[0], dict) and items[0].get("visibility") == "public"):
        raise CheckError("Unexpected catalog visibility or row count")
    return total


def smoke(origin=DEFAULT):
    origin = origin.rstrip("/")
    url = urlsplit(origin)
    if (not url.hostname or url.username is not None or url.path or url.query or url.fragment
            or not (url.scheme == "https" or (url.scheme == "http" and
                    url.hostname in ("localhost", "127.0.0.1", "::1")))):
        raise CheckError("Expected a TLS origin or a loopback HTTP origin")
    opener = build_opener(NoRedirect)

    def get(path, allowed_types):
        try:
            with opener.open(origin + path, timeout=10) as response:
                if response.status != 200 or response.headers.get_content_type() not in allowed_types:
                    raise CheckError(f"{path} unexpected HTTP status or content type")
                body = response.read(1048577)
                if not body or body.lstrip().startswith(b"<") and "text/html" not in allowed_types:
                    raise CheckError(f"{path} empty or unexpected HTML response")
                return body
        except HTTPError as error:
            raise CheckError(f"{path} HTTP {error.code}") from None

    def api(path):
        payload = json.loads(get(path, ("application/json",)))
        if not isinstance(payload, dict):
            raise CheckError(f"{path} expected a JSON object")
        return payload

    html = get("/", ("text/html",)).decode("utf-8")
    if not re.search(r"<title>\s*skill[ -]?hub\s*</title>", html, re.I):
        raise CheckError("Incorrect virtual host or page title")
    entry = Entry()
    entry.feed(html)
    for kind, types in (("js", ("application/javascript", "text/javascript")),
                        ("css", ("text/css",))):
        asset = entry.assets.get(kind, "")
        if not re.fullmatch(r"/assets/[\w.-]+\." + kind, asset):
            raise CheckError(f"Missing or unexpected {kind} asset URL")
        get(asset, types)
    if api("/api/v1/healthz").get("status") != "ok":
        raise CheckError("Unhealthy service")
    total = check_catalog(api(LIST))

    # Verify access policy without requesting file contents, using anonymous requests.
    for path, method, allowed in (
        ("/api/v1/my/skills", "GET", (401, 403)),
        ("/api/v1/admin/stats", "GET", (401, 403)),
        ("/.env", "HEAD", (403, 404)),
        ("/.git/config", "HEAD", (403, 404)),
        ("/data/app.db", "HEAD", (403, 404)),
    ):
        try:
            with opener.open(Request(origin + path, method=method), timeout=10) as response:
                status = response.status
        except HTTPError as error:
            status = error.code
            error.close()
        if status not in allowed:
            raise CheckError(f"{path} unexpected anonymous HTTP {status}")
    return total


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("origin", nargs="?", default=DEFAULT)
    try:
        total = smoke(parser.parse_args().origin)
    except (CheckError, OSError, ValueError) as exc:
        print("Skill Hub check failed:", exc, file=sys.stderr)
        sys.exit(1)
    print(f"Skill Hub OK ({total} public skills)")
