# -*- coding: utf-8 -*-
"""mock_server —— 仅用 Python 标准库实现的本地假 skill-hub 服务端，供 CLI e2e 测试使用。

用法::

    hub = MockHub().start()
    hub.search_items = [...]          # 跑 CLI 之前按需编程响应
    hub.latest = {"version": "1.2.3"}
    hub.download_bytes = make_zip({"SKILL.md": "name: my-skill\\n"})
    hub.url                           # http://127.0.0.1:<随机端口>
    hub.requests                      # 已收到的请求记录（path/query/headers）
    hub.stop()

支持的端点（自动加 /api/v1 前缀）：
  GET /skills                    -> 搜索结果（search_items/search_page/search_total）
  GET /skills/<owner>/<name>     -> 技能详情（detail；detail_raw 可返回任意原始字节）
  GET /skills/<owner>/<name>/latest       -> 最新版本（latest）
  GET /skills/<owner>/<name>/download     -> zip 字节（download_bytes）
任意端点可配 4xx/5xx 状态码（*_status），CLI 端 HTTPError 分支由此触发。
"""
import io
import json
import re
import socket
import threading
import urllib.parse
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

API_PREFIX = "/api/v1"
_JSON_HEADERS = {"Content-Type": "application/json; charset=utf-8"}


def make_zip(files):
    """构造内存中的 zip 字节流。files: {条目名: str | bytes}。

    平台限制（实测 Python 3.12 / Windows）：zipfile.ZipInfo.filename 是带
    规范化 setter 的 property，写入端与读取端都会把条目名中的 ``\\`` 改写为
    ``/``（连手工构造的原始 zip 字节流都会在读回时被规范化）。因此本模块
    无法造出含反斜杠条目名的 zip；_safe_members 的反斜杠分支在 Windows 上
    只能用 stub namelist 直接驱动（见 test_cli.py::TestSafeMembers）。
    """
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        for name, data in files.items():
            if isinstance(data, str):
                data = data.encode("utf-8")
            zf.writestr(name, data)
    return buf.getvalue()


def free_tcp_port():
    """取一个当前空闲的 TCP 端口（用于“连接被拒绝”类测试）。"""
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


class _Handler(BaseHTTPRequestHandler):
    """把请求转交给 MockHub.respond()，并记录 path/query/headers。"""

    def log_message(self, fmt, *args):  # 静默访问日志，避免污染 pytest 输出
        pass

    def do_GET(self):
        hub = self.server.hub
        parsed = urllib.parse.urlparse(self.path)
        query = {k: v[0] for k, v in urllib.parse.parse_qs(parsed.query).items()}
        hub.requests.append({
            "path": parsed.path,
            "query": query,
            "headers": {
                "Authorization": self.headers.get("Authorization", ""),
                "User-Agent": self.headers.get("User-Agent", ""),
            },
        })
        try:
            status, headers, body = hub.respond(parsed.path, query)
        except Exception as exc:  # 兜底，避免连接悬挂导致 CLI 端 60s 超时
            status = 500
            headers = dict(_JSON_HEADERS)
            body = json.dumps({"message": "mock server error: %r" % (exc,)},
                              ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        for key, value in headers.items():
            self.send_header(key, value)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


class MockHub:
    """可编程假服务端：测试直接改实例属性后再执行 CLI 子进程。"""

    def __init__(self):
        # /skills 搜索
        self.search_items = []
        self.search_page = 1
        self.search_total = 0
        self.search_status = 200
        # /skills/<owner>/<name> 详情
        self.detail = {}
        self.detail_status = 200
        self.detail_raw = None          # 设置后按原始字节返回（可构造“200 非 JSON”）
        # /latest
        self.latest = {"version": "1.0.0"}
        self.latest_status = 200
        # /download
        self.download_bytes = b""
        self.download_status = 200
        # 错误响应体里的 message
        self.error_message = None
        # 请求记录
        self.requests = []
        self._server = None
        self._thread = None

    # ---------------------------------------------------------- 生命周期
    def start(self):
        self._server = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
        self._server.hub = self
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()
        return self

    def stop(self):
        if self._server is not None:
            self._server.shutdown()
            self._server.server_close()
            if self._thread is not None:
                self._thread.join(timeout=5)
            self._server = None
            self._thread = None

    @property
    def url(self):
        if self._server is None:
            raise RuntimeError("MockHub 未启动")
        return "http://127.0.0.1:%d" % self._server.server_address[1]

    # ---------------------------------------------------------- 查询辅助
    def requests_to(self, path_suffix):
        return [r for r in self.requests if r["path"].endswith(path_suffix)]

    # ---------------------------------------------------------- 路由
    def _error_body(self, status):
        message = self.error_message or ("mock error %d" % status)
        return json.dumps({"message": message}, ensure_ascii=False).encode("utf-8")

    def respond(self, path, query):
        """返回 (status, headers, body_bytes)。"""
        if not path.startswith(API_PREFIX):
            return 404, dict(_JSON_HEADERS), self._error_body(404)
        sub = path[len(API_PREFIX):]

        if sub.rstrip("/") == "/skills":                       # 搜索
            if self.search_status >= 400:
                return self.search_status, dict(_JSON_HEADERS), self._error_body(self.search_status)
            body = {"items": self.search_items, "page": self.search_page,
                    "size": 20, "total": self.search_total}
            return 200, dict(_JSON_HEADERS), json.dumps(body, ensure_ascii=False).encode("utf-8")

        m = re.fullmatch(r"/skills/([^/]+)/([^/]+)(/latest|/download)?", sub)
        if not m:
            return 404, dict(_JSON_HEADERS), self._error_body(404)
        action = m.group(3) or ""

        if action == "":                                       # 详情
            if self.detail_raw is not None:
                return self.detail_status, dict(_JSON_HEADERS), self.detail_raw
            if self.detail_status >= 400:
                return self.detail_status, dict(_JSON_HEADERS), self._error_body(self.detail_status)
            return 200, dict(_JSON_HEADERS), json.dumps(self.detail, ensure_ascii=False).encode("utf-8")

        if action == "/latest":                                # 最新版本
            if self.latest_status >= 400:
                return self.latest_status, dict(_JSON_HEADERS), self._error_body(self.latest_status)
            return 200, dict(_JSON_HEADERS), json.dumps(self.latest, ensure_ascii=False).encode("utf-8")

        # /download                                            # 下载 zip
        if self.download_status >= 400:
            return self.download_status, dict(_JSON_HEADERS), self._error_body(self.download_status)
        return 200, {"Content-Type": "application/zip"}, self.download_bytes
