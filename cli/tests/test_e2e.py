# -*- coding: utf-8 -*-
"""cli/skillhub.py 命令级 e2e 测试。

真实子进程执行 `python cli/skillhub.py`，请求本地 MockHub 假服务端。
环境隔离：SKILLHUB_URL 指向 mock、USERPROFILE/HOME 重定向到 tmp_path、
no_proxy=* 旁路系统代理 —— 全程不触碰真实 ~/.skillhub/config.json。

注意：skillhub.py 的 _die 通过 sys.exit 退出，子进程方式天然校验退出码。
"""
import hashlib
import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

from mock_server import free_tcp_port, make_zip

CLI_SCRIPT = Path(__file__).resolve().parents[1] / "skillhub.py"


@pytest.fixture()
def run(tmp_path):
    """返回 run(args, hub=None, extra_env=None)：以隔离环境执行 CLI 子进程。"""
    home = tmp_path / "home"
    home.mkdir()

    def _run(args, hub=None, extra_env=None):
        env = dict(os.environ)
        if hub is not None:
            env["SKILLHUB_URL"] = hub.url
        else:
            env.pop("SKILLHUB_URL", None)   # 未给 hub 时不得残留真实地址
        env["SKILLHUB_TOKEN"] = "e2e-token"
        env["USERPROFILE"] = str(home)
        env["HOME"] = str(home)
        env["NO_PROXY"] = "*"
        env["no_proxy"] = "*"
        env.pop("SKILLHUB_SKILLS_DIR", None)
        if extra_env:
            env.update(extra_env)
        return subprocess.run(
            [sys.executable, str(CLI_SCRIPT)] + list(args),
            capture_output=True, env=env, timeout=60,
            encoding="utf-8", errors="replace")

    return _run


# ================================================================ search
class TestSearchE2E:
    def test_lists_items_and_page_count(self, run, mock_hub):
        mock_hub.search_items = [
            {"owner": "alice", "name": "demo", "latest_version": "1.2.3",
             "download_count": 12, "description": "第一版演示技能"},
            {"owner": "bob", "name": "toolkit", "latest_version": "0.9.0",
             "download_count": 300, "description": "工具箱"},
        ]
        mock_hub.search_page, mock_hub.search_total = 2, 45
        proc = run(["search", "demo", "--page", "2"], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        out = proc.stdout
        assert "alice/demo" in out and "bob/toolkit" in out
        assert "第 2/3 页" in out                      # (45+19)//20 == 3
        req = mock_hub.requests_to("/api/v1/skills")[0]
        assert req["query"] == {"query": "demo", "page": "2", "size": "20"}
        assert req["headers"]["Authorization"] == "Bearer e2e-token"

    def test_no_results(self, run, mock_hub):
        proc = run(["search", "nothing-matches"], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert "(无结果)" in proc.stdout
        assert "第 1/1 页" in proc.stdout

    def test_server_down_exits_3(self, run):
        proc = run(["search", "x"],
                   extra_env={"SKILLHUB_URL": "http://127.0.0.1:%d" % free_tcp_port()})
        assert proc.returncode == 3
        assert "无法连接服务器" in proc.stdout


# ================================================================ info
class TestInfoE2E:
    def test_prints_detail_and_git_url(self, run, mock_hub):
        mock_hub.detail = {
            "name": "demo", "display_name": "演示技能",
            "description": "用于 e2e 测试", "latest_version": "2.0.0",
            "category": "testing", "tags": ["demo", "e2e"],
            "download_count": 7, "owner": "alice", "updated_at": "2026-12-15",
        }
        proc = run(["info", "alice/demo"], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        out = proc.stdout
        assert "名称:     alice/demo" in out
        assert "显示名:   演示技能" in out
        assert "版本:     2.0.0" in out
        assert "分类:     testing" in out
        assert "标签:     demo, e2e" in out
        assert "下载量:   7" in out
        assert "skillhub install alice/demo" in out
        assert "git clone %s/git/alice/demo.git" % mock_hub.url in out

    def test_http_401_exits_2(self, run, mock_hub):
        mock_hub.detail_status = 401
        proc = run(["info", "alice/demo"], hub=mock_hub)
        assert proc.returncode == 2
        assert "未授权(401)" in proc.stdout

    def test_http_404_exits_1_with_status_text(self, run, mock_hub):
        # 回归：通用 HTTP 错误统一退出码 1，消息仍含 'HTTP 404' 状态字样
        mock_hub.detail_status = 404
        proc = run(["info", "alice/demo"], hub=mock_hub)
        assert proc.returncode == 1
        assert "HTTP 404" in proc.stdout

    def test_non_json_200_graceful_exit(self, run, mock_hub):
        # 回归：HTTP 200 但响应体非 JSON → 优雅报错退出码 1，stderr 无 traceback
        mock_hub.detail_raw = b"<html>Bad Gateway</html>"
        proc = run(["info", "alice/demo"], hub=mock_hub)
        assert proc.returncode == 1
        assert "不是合法 JSON" in proc.stdout
        assert proc.stderr == ""


# ================================================================ install
class TestInstallE2E:
    SKILL_FILES = {
        "SKILL.md": "name: my-skill\n---\n# 演示\n正文内容 content\n",
        "scripts/run.py": "print('ok')\n",
    }

    def test_install_to_explicit_dir(self, run, mock_hub, tmp_path):
        mock_hub.latest = {"version": "1.2.3"}
        mock_hub.download_bytes = make_zip(self.SKILL_FILES)
        dest = tmp_path / "skills"
        proc = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        out = proc.stdout
        assert "拉取 alice/demo v1.2.3 ..." in out
        assert "✓ 已安装 alice/demo v1.2.3" in out
        assert "2 个文件" in out
        assert hashlib.sha256(mock_hub.download_bytes).hexdigest()[:12] in out
        # SKILL.md 的 name 字段决定子目录名
        skill_md = dest / "my-skill" / "SKILL.md"
        assert skill_md.is_file()
        assert "正文内容 content" in skill_md.read_text(encoding="utf-8")
        assert (dest / "my-skill" / "scripts" / "run.py").is_file()
        # 未指定 --version 时应先请求 latest，再携带版本号下载
        assert mock_hub.requests_to("/latest")
        dl = mock_hub.requests_to("/download")[0]
        assert dl["query"] == {"format": "zip", "version": "1.2.3"}

    def test_install_uses_ref_name_without_name_field(self, run, mock_hub, tmp_path):
        mock_hub.download_bytes = make_zip({"SKILL.md": "---\n# 没有 name 字段\n", "a.txt": "1"})
        dest = tmp_path / "skills"
        proc = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert (dest / "demo" / "SKILL.md").is_file()

    def test_install_honors_version_flag(self, run, mock_hub, tmp_path):
        mock_hub.download_bytes = make_zip({"SKILL.md": "name: my-skill\n"})
        dest = tmp_path / "skills"
        proc = run(["install", "alice/demo", "--version", "9.9.9", "--dir", str(dest)],
                   hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert "v9.9.9" in proc.stdout
        assert not mock_hub.requests_to("/latest")     # 指定版本后不再请求 latest
        assert mock_hub.requests_to("/download")[0]["query"]["version"] == "9.9.9"

    def test_install_env_skills_dir(self, run, mock_hub, tmp_path):
        mock_hub.download_bytes = make_zip({"SKILL.md": "name: env-skill\n"})
        envdir = tmp_path / "env-skills"
        proc = run(["install", "alice/demo"], hub=mock_hub,
                   extra_env={"SKILLHUB_SKILLS_DIR": str(envdir)})
        assert proc.returncode == 0, proc.stderr
        assert (envdir / "env-skill" / "SKILL.md").is_file()

    def test_install_existing_dir_fails_without_force(self, run, mock_hub, tmp_path):
        dest = tmp_path / "skills"
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my-skill\n", "f.txt": "内容 A"})
        first = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert first.returncode == 0, first.stderr
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my-skill\n", "f.txt": "内容 B"})
        second = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert second.returncode == 1
        assert "目标目录已存在" in second.stdout
        assert "--force" in second.stdout
        # 不加 --force 不得覆盖已有内容
        f = dest / "my-skill" / "f.txt"
        assert f.read_text(encoding="utf-8") == "内容 A"

    def test_install_force_overwrites(self, run, mock_hub, tmp_path):
        dest = tmp_path / "skills"
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my-skill\n", "f.txt": "内容 A"})
        assert run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub).returncode == 0
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my-skill\n", "f.txt": "内容 B"})
        proc = run(["install", "alice/demo", "--dir", str(dest), "--force"], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert (dest / "my-skill" / "f.txt").read_text(encoding="utf-8") == "内容 B"

    def test_install_bad_zip_fails(self, run, mock_hub, tmp_path):
        mock_hub.download_bytes = b"this is definitely not a zip"
        proc = run(["install", "alice/demo", "--dir", str(tmp_path / "s")], hub=mock_hub)
        assert proc.returncode == 1
        assert "不是合法 zip" in proc.stdout

    def test_install_download_404(self, run, mock_hub, tmp_path):
        # 回归：通用 HTTP 错误统一退出码 1，消息仍含 'HTTP 404'
        mock_hub.download_status = 404
        proc = run(["install", "alice/demo", "--dir", str(tmp_path / "s")], hub=mock_hub)
        assert proc.returncode == 1
        assert "HTTP 404" in proc.stdout

    def test_install_latest_missing_version_dies(self, run, mock_hub, tmp_path):
        mock_hub.latest = {}
        proc = run(["install", "alice/demo", "--dir", str(tmp_path / "s")], hub=mock_hub)
        assert proc.returncode == 1
        assert "服务端未返回最新版本号" in proc.stdout

    @pytest.mark.parametrize("bad_name", [
        pytest.param("../evil", id="parent-traversal"),
        pytest.param("a/b", id="nested-slash"),
        pytest.param("C:/evil", id="windows-abs"),
        pytest.param(".", id="dot"),
        pytest.param("..", id="dotdot"),
    ])
    def test_install_rejects_unsafe_pkg_name(self, run, mock_hub, tmp_path, bad_name):
        # 回归：SKILL.md name 字段白名单校验（防目录逃逸/绝对路径/任意嵌套）；
        # 校验发生在建目录/解压之前 → 磁盘无任何写入。
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: %s\n" % bad_name, "f.txt": "x"})
        dest = tmp_path / "skills"
        proc = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert proc.returncode == 1
        assert "非法字符" in proc.stdout
        assert not dest.exists()                  # 目标根目录未被创建（校验先行）
        assert not (tmp_path / "evil").exists()   # ../evil 的逃逸目标不存在

    def test_install_accepts_valid_dotted_name(self, run, mock_hub, tmp_path):
        # 回归：白名单内的合法名字（字母开头，可含点/连字符/下划线）正常安装
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my.skill_v2-x\n", "f.txt": "1"})
        dest = tmp_path / "skills"
        proc = run(["install", "alice/demo", "--dir", str(dest)], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert (dest / "my.skill_v2-x" / "SKILL.md").is_file()
        assert "my.skill_v2-x" in proc.stdout

    def test_install_force_removes_same_name_file(self, run, mock_hub, tmp_path):
        # 回归：--force 且目标为同名"文件"（非目录）→ os.remove 后正常安装，不再崩溃
        dest = tmp_path / "skills"
        dest.mkdir(parents=True)
        target = dest / "my-skill"
        target.write_text("占用同名路径的旧文件", encoding="utf-8")
        mock_hub.download_bytes = make_zip(
            {"SKILL.md": "name: my-skill\n", "f.txt": "新内容"})
        proc = run(["install", "alice/demo", "--dir", str(dest), "--force"], hub=mock_hub)
        assert proc.returncode == 0, proc.stderr
        assert target.is_dir()                    # 同名文件已被移除并替换为目录
        assert (target / "SKILL.md").is_file()
        assert (target / "f.txt").read_text(encoding="utf-8") == "新内容"


# ================================================================ token / url（配置落盘走重定向 home）
class TestTokenUrlSetE2E:
    def test_token_set_writes_to_redirected_home(self, run, tmp_path):
        proc = run(["token", "set", "tok-abc123"])
        assert proc.returncode == 0, proc.stderr
        assert "token 已写入" in proc.stdout
        cfg = tmp_path / "home" / ".skillhub" / "config.json"
        assert cfg.is_file()
        assert json.loads(cfg.read_text(encoding="utf-8"))["token"] == "tok-abc123"

    def test_url_set_then_config_used_by_search(self, run, mock_hub, tmp_path):
        # url set 写入（重定向后的）配置；随后不带 SKILLHUB_URL 跑 search，
        # CLI 应回退读配置文件并命中 mock —— 验证 config 回退链路。
        proc = run(["url", "set", mock_hub.url])
        assert proc.returncode == 0, proc.stderr
        cfg = tmp_path / "home" / ".skillhub" / "config.json"
        assert json.loads(cfg.read_text(encoding="utf-8"))["url"] == mock_hub.url
        proc = run(["search", "kw"])
        assert proc.returncode == 0, proc.stderr
        assert mock_hub.requests_to("/api/v1/skills")
