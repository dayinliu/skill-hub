# -*- coding: utf-8 -*-
"""cli/skillhub.py 单元测试：纯函数、config 读写、base_url/auth_headers、argparse 分发、api_get。

运行：cd cli && python -m pytest tests -v
"""
import io
import os
import zipfile

import pytest

import skillhub
from mock_server import free_tcp_port, make_zip


def _zf(files):
    """从 {条目名: 内容} 构造内存 ZipFile。"""
    return zipfile.ZipFile(io.BytesIO(make_zip(files)))


# ================================================================ _split_ref
class TestSplitRef:
    def test_normal(self):
        assert skillhub._split_ref("alice/demo") == ("alice", "demo")

    def test_nested_name_kept_verbatim(self):
        # 文档化现状：第二个 "/" 之后整体作为 name（ref.split("/", 1)）
        assert skillhub._split_ref("alice/demo/sub") == ("alice", "demo/sub")

    def test_no_slash_dies(self, capsys):
        with pytest.raises(SystemExit) as ei:
            skillhub._split_ref("nodemo")
        assert ei.value.code == 1
        out = capsys.readouterr().out  # readouterr 只能取一次，须先存变量
        assert "ERROR:" in out
        assert "技能引用格式" in out

    def test_empty_owner_dies(self, capsys):
        with pytest.raises(SystemExit) as ei:
            skillhub._split_ref("/demo")
        assert ei.value.code == 1
        assert "技能引用格式" in capsys.readouterr().out

    def test_empty_name_dies(self):
        with pytest.raises(SystemExit):
            skillhub._split_ref("alice/")

    def test_only_slash_dies(self):
        with pytest.raises(SystemExit):
            skillhub._split_ref("/")


# ================================================================ _safe_members
class TestSafeMembers:
    def test_root_skill_md(self):
        zf = _zf({"SKILL.md": "name: a\n", "lib/x.py": "x=1"})
        assert skillhub._safe_members(zf) == ""

    def test_single_top_dir(self):
        zf = _zf({"myskill/SKILL.md": "name: a\n", "myskill/lib/x.py": "x=1"})
        assert skillhub._safe_members(zf) == "myskill/"

    def test_picks_dir_containing_skill_md_among_sorted_roots(self):
        # 顶层目录不含 SKILL.md 的（alpha）会被跳过，选中含 SKILL.md 的 beta/
        zf = _zf({"beta/SKILL.md": "x", "alpha/readme.txt": "y"})
        assert skillhub._safe_members(zf) == "beta/"

    def test_root_priority_over_dir(self):
        zf = _zf({"SKILL.md": "root", "pkg/SKILL.md": "inner"})
        assert skillhub._safe_members(zf) == ""

    def test_directory_entries_are_skipped_for_root_detection(self):
        zf = _zf({"dir/": b"", "dir/SKILL.md": "a"})
        assert skillhub._safe_members(zf) == "dir/"

    def test_unsafe_directory_entry_dies(self, capsys):
        # 回归：目录条目（'xx/' 结尾）同样参与安全检查，`../x/` 不再绕过。
        # （Windows zipfile 只归一化反斜杠，'..' 会按原样写入 zip 条目名）
        with pytest.raises(SystemExit) as ei:
            skillhub._safe_members(_zf({"SKILL.md": "name: ok\n", "evil/../x/": b""}))
        assert ei.value.code == 1
        assert "不安全路径" in capsys.readouterr().out

    @pytest.mark.parametrize("bad_files", [
        pytest.param({"../escape.txt": "x"}, id="parent-traversal"),
        pytest.param({"good/../../evil.txt": "x"}, id="mid-traversal"),
        pytest.param({"/abs/SKILL.md": "x"}, id="absolute-path"),
    ])
    def test_unsafe_paths_die(self, bad_files, capsys):
        with pytest.raises(SystemExit) as ei:
            skillhub._safe_members(_zf(bad_files))
        assert ei.value.code == 1
        assert "不安全路径" in capsys.readouterr().out

    def test_backslash_name_dies(self, capsys):
        # Windows 上 Python 3.12 zipfile 在写入/读回条目名时都会把 '\' 规范成
        # '/'（连手工构造的原始 zip 也不例外），因此无法用真实 zip 触达该分支；
        # 用 stub namelist 直接驱动 _safe_members 的反斜杠检查逻辑。
        class _StubZip:
            def __init__(self, names):
                self._names = names

            def namelist(self):
                return list(self._names)

        with pytest.raises(SystemExit) as ei:
            skillhub._safe_members(_StubZip(["win\\path.txt"]))
        assert ei.value.code == 1
        assert "不安全路径" in capsys.readouterr().out

    def test_no_skill_md_dies(self, capsys):
        with pytest.raises(SystemExit) as ei:
            skillhub._safe_members(_zf({"only.txt": "x", "sub/nested.txt": "y"}))
        assert ei.value.code == 1
        assert "未找到 SKILL.md" in capsys.readouterr().out

    def test_skill_md_too_deep_dies(self, capsys):
        # SKILL.md 在二层目录内（outer/inner/SKILL.md）不算合法布局
        with pytest.raises(SystemExit):
            skillhub._safe_members(_zf({"outer/inner/SKILL.md": "x"}))

    def test_dotdot_like_name_is_allowed(self):
        # 文档化现状：仅按路径段精确匹配 ".."，"a..b" 不受影响
        assert skillhub._safe_members(_zf({"a..b/SKILL.md": "x"})) == "a..b/"


# ================================================================ _target_dir
class TestTargetDir:
    def test_override_absolute(self, tmp_path):
        d = tmp_path / "custom-skills"
        assert os.path.normcase(skillhub._target_dir(str(d))) == os.path.normcase(str(d))

    def test_override_expands_user(self, tmp_home):
        expected = os.path.abspath(os.path.join(str(tmp_home), "rel-skills"))
        assert os.path.normcase(skillhub._target_dir("~/rel-skills")) == os.path.normcase(expected)

    def test_env_var_used_even_if_missing_on_disk(self, tmp_path, monkeypatch):
        d = tmp_path / "env-skills"
        monkeypatch.setenv("SKILLHUB_SKILLS_DIR", str(d))
        assert os.path.normcase(skillhub._target_dir()) == os.path.normcase(str(d))

    def test_env_var_expands_user(self, tmp_home, monkeypatch):
        monkeypatch.setenv("SKILLHUB_SKILLS_DIR", "~/env-rel")
        expected = os.path.abspath(os.path.join(str(tmp_home), "env-rel"))
        assert os.path.normcase(skillhub._target_dir()) == os.path.normcase(expected)

    def test_default_fallback_skillhub_skills(self, tmp_home):
        expected = os.path.join(str(tmp_home), ".skillhub", "skills")
        assert os.path.normcase(skillhub._target_dir()) == os.path.normcase(expected)

    def test_prefers_dsh_skills_dir(self, tmp_home):
        (tmp_home / ".dsh" / "skills").mkdir(parents=True)
        assert os.path.normcase(skillhub._target_dir()) == \
            os.path.normcase(str(tmp_home / ".dsh" / "skills"))

    def test_falls_back_to_claude_skills_dir(self, tmp_home):
        (tmp_home / ".claude" / "skills").mkdir(parents=True)
        assert os.path.normcase(skillhub._target_dir()) == \
            os.path.normcase(str(tmp_home / ".claude" / "skills"))

    def test_dsh_wins_over_claude(self, tmp_home):
        (tmp_home / ".dsh" / "skills").mkdir(parents=True)
        (tmp_home / ".claude" / "skills").mkdir(parents=True)
        assert ".dsh" in skillhub._target_dir()

    def test_override_beats_env(self, tmp_path, tmp_home, monkeypatch):
        monkeypatch.setenv("SKILLHUB_SKILLS_DIR", str(tmp_path / "env"))
        assert os.path.normcase(skillhub._target_dir(str(tmp_path / "ovr"))) == \
            os.path.normcase(str(tmp_path / "ovr"))


# ================================================================ _print_skills
class TestPrintSkills:
    def test_empty_list(self, capsys):
        skillhub._print_skills([])
        assert "(无结果)" in capsys.readouterr().out

    def test_formats_fields(self, capsys):
        skillhub._print_skills([{
            "owner": "alice", "name": "demo", "latest_version": "1.2.3",
            "download_count": 42, "description": "A demo skill",
        }])
        out = capsys.readouterr().out
        assert "alice/demo" in out
        assert "v1.2.3" in out
        assert "42" in out
        assert "A demo skill" in out

    def test_owner_name_fallback(self, capsys):
        skillhub._print_skills([{"owner_name": "bob", "name": "x2"}])
        assert "bob/x2" in capsys.readouterr().out

    def test_missing_fields_placeholders(self, capsys):
        skillhub._print_skills([{"owner": "alice"}])
        out = capsys.readouterr().out
        assert "alice/?" in out
        assert "v-" in out

    def test_description_truncated_to_60(self, capsys):
        skillhub._print_skills([{"owner": "a", "name": "b", "description": "x" * 100}])
        out = capsys.readouterr().out
        assert "x" * 61 not in out
        assert "x" * 60 in out

    def test_multiple_items_one_line_each(self, capsys):
        skillhub._print_skills([{"owner": "a", "name": "b"}, {"owner": "c", "name": "d"}])
        out = capsys.readouterr().out
        assert "a/b" in out and "c/d" in out
        assert len(out.strip().splitlines()) == 2


# ================================================================ config 读写
class TestConfig:
    def test_save_load_roundtrip(self):
        cfg = {"url": "https://hub.example.com/", "token": "secret-token", "备注": "中文值"}
        skillhub.save_config(cfg)
        assert skillhub.load_config() == cfg

    def test_save_creates_dir_and_file(self):
        assert not os.path.exists(skillhub.CONFIG_PATH)
        skillhub.save_config({"token": "t"})
        assert os.path.isfile(skillhub.CONFIG_PATH)
        raw = io.open(skillhub.CONFIG_PATH, "r", encoding="utf-8").read()
        assert json_has_token(raw)

    def test_load_missing_file_returns_empty_dict(self):
        assert skillhub.load_config() == {}

    def test_load_bad_json_returns_empty_dict(self):
        skillhub.save_config({"url": "x"})  # 先建立配置目录
        with io.open(skillhub.CONFIG_PATH, "w", encoding="utf-8") as f:
            f.write("not-json{{{")
        assert skillhub.load_config() == {}

    def test_load_empty_file_returns_empty_dict(self):
        skillhub.save_config({"url": "x"})
        io.open(skillhub.CONFIG_PATH, "w", encoding="utf-8").close()
        assert skillhub.load_config() == {}

    def test_save_overwrites_previous(self):
        skillhub.save_config({"token": "old"})
        skillhub.save_config({"token": "new"})
        assert skillhub.load_config() == {"token": "new"}

    @pytest.mark.parametrize("raw", [
        pytest.param("[1, 2]", id="array"),
        pytest.param('"just-a-string"', id="string"),
        pytest.param("123", id="number"),
        pytest.param("null", id="null"),
    ])
    def test_load_non_dict_json_returns_empty_dict(self, raw):
        # 回归：合法 JSON 但非 dict（数组/字符串/数字/null）→ 返回 {} 而非原样透传
        skillhub.save_config({"seed": "x"})  # 先建立配置目录
        with io.open(skillhub.CONFIG_PATH, "w", encoding="utf-8") as f:
            f.write(raw)
        assert skillhub.load_config() == {}

    def test_non_dict_config_falls_back_to_default_url(self):
        # 回归：非 dict 配置不再让 base_url() 抛 AttributeError，正常回退默认值
        skillhub.save_config({"seed": "x"})
        with io.open(skillhub.CONFIG_PATH, "w", encoding="utf-8") as f:
            f.write("[1, 2]")
        assert skillhub.base_url() == "https://skillhub.dylnn.online"


def json_has_token(raw):
    import json
    return json.loads(raw).get("token") == "t"


# ================================================================ base_url / auth_headers
class TestBaseUrlAndAuth:
    def test_env_overrides_config(self, monkeypatch):
        skillhub.save_config({"url": "http://cfg.example"})
        monkeypatch.setenv("SKILLHUB_URL", "http://env.example/")
        assert skillhub.base_url() == "http://env.example"

    def test_config_fallback(self):
        skillhub.save_config({"url": "http://cfg.example/"})
        assert skillhub.base_url() == "http://cfg.example"

    def test_builtin_default_when_nothing_set(self):
        assert skillhub.base_url() == "https://skillhub.dylnn.online"

    def test_empty_env_string_falls_through_to_config(self, monkeypatch):
        skillhub.save_config({"url": "http://cfg.example"})
        monkeypatch.setenv("SKILLHUB_URL", "")
        assert skillhub.base_url() == "http://cfg.example"

    def test_default_has_no_trailing_slash(self):
        assert not skillhub.base_url().endswith("/")

    def test_auth_header_from_env(self, monkeypatch):
        monkeypatch.setenv("SKILLHUB_TOKEN", "tok-env")
        assert skillhub.auth_headers() == {"Authorization": "Bearer tok-env"}

    def test_auth_header_from_config(self):
        skillhub.save_config({"token": "tok-cfg"})
        assert skillhub.auth_headers() == {"Authorization": "Bearer tok-cfg"}

    def test_auth_header_empty_when_no_token(self):
        assert skillhub.auth_headers() == {}

    def test_env_token_wins_over_config(self, monkeypatch):
        skillhub.save_config({"token": "tok-cfg"})
        monkeypatch.setenv("SKILLHUB_TOKEN", "tok-env")
        assert skillhub.auth_headers() == {"Authorization": "Bearer tok-env"}

    def test_empty_env_token_falls_to_config(self, monkeypatch):
        skillhub.save_config({"token": "tok-cfg"})
        monkeypatch.setenv("SKILLHUB_TOKEN", "")
        assert skillhub.auth_headers() == {"Authorization": "Bearer tok-cfg"}


# ================================================================ argparse 分发
class TestMainArgparse:
    @staticmethod
    def _record(monkeypatch, name):
        calls = []
        monkeypatch.setattr(skillhub, name, lambda args: calls.append(dict(vars(args))))
        return calls

    def test_search_dispatch(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_search")
        skillhub.main(["search", "kw", "--page", "3"])
        assert len(calls) == 1
        assert calls[0]["keyword"] == "kw"
        assert calls[0]["page"] == 3

    def test_search_default_keyword_and_page(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_search")
        skillhub.main(["search"])
        assert calls[0]["keyword"] == ""
        assert calls[0]["page"] == 1

    def test_install_dispatch(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_install")
        skillhub.main(["install", "a/b", "--dir", "D:\\x", "--force", "--version", "2.0.0"])
        ns = calls[0]
        assert ns["ref"] == "a/b"
        assert ns["dir"] == "D:\\x"
        assert ns["force"] is True
        assert ns["version"] == "2.0.0"

    def test_install_defaults(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_install")
        skillhub.main(["install", "a/b"])
        ns = calls[0]
        assert ns["dir"] is None
        assert ns["force"] is False
        assert ns["version"] is None

    def test_info_dispatch(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_info")
        skillhub.main(["info", "alice/demo"])
        assert calls[0]["ref"] == "alice/demo"

    def test_token_set_dispatch(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_token_set")
        skillhub.main(["token", "set", "TOK"])
        assert calls[0]["token"] == "TOK"

    def test_url_set_dispatch(self, monkeypatch):
        calls = self._record(monkeypatch, "cmd_url_set")
        skillhub.main(["url", "set", "http://hub.example//"])
        assert calls[0]["url"] == "http://hub.example//"

    @pytest.mark.parametrize("argv", [
        pytest.param([], id="no-subcommand"),
        pytest.param(["bogus"], id="unknown-command"),
        pytest.param(["install"], id="install-missing-ref"),
        pytest.param(["search", "kw", "--page", "abc"], id="bad-page-int"),
        pytest.param(["token"], id="token-missing-subcmd"),
        pytest.param(["token", "list"], id="token-unknown-subcmd"),
        pytest.param(["url"], id="url-missing-subcmd"),
        pytest.param(["url", "get"], id="url-unknown-subcmd"),
    ])
    def test_invalid_usage_exits_2(self, argv, capsys):
        with pytest.raises(SystemExit) as ei:
            skillhub.main(argv)
        assert ei.value.code == 2
        assert "usage" in capsys.readouterr().err


# ================================================================ token/url 命令（写盘集成）
class TestTokenUrlSetCommands:
    def test_token_set_writes_patched_config(self, capsys):
        skillhub.main(["token", "set", "abc123"])
        assert skillhub.load_config() == {"token": "abc123"}
        out = capsys.readouterr().out
        assert "token 已写入" in out
        assert skillhub.CONFIG_PATH in out  # 输出的路径是隔离后的 tmp 路径

    def test_url_set_strips_trailing_slash(self, capsys):
        skillhub.main(["url", "set", "http://hub.example//"])
        assert skillhub.load_config() == {"url": "http://hub.example"}
        assert "服务地址已设为 http://hub.example" in capsys.readouterr().out


# ================================================================ api_get（进程内 + mock）
class TestApiGet:
    def test_returns_parsed_json_with_headers(self, mock_hub, monkeypatch):
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        monkeypatch.setenv("SKILLHUB_TOKEN", "tok-xyz")
        assert skillhub.api_get("/skills/x/y") == {}
        req = mock_hub.requests[0]
        assert req["path"] == "/api/v1/skills/x/y"
        assert req["headers"]["Authorization"] == "Bearer tok-xyz"
        assert req["headers"]["User-Agent"] == "skillhub-cli/1.0"

    def test_query_params_encoded(self, mock_hub, monkeypatch):
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        skillhub.api_get("/skills", {"query": "py thon", "page": 2, "size": 20})
        assert mock_hub.requests[0]["query"] == {"query": "py thon", "page": "2", "size": "20"}

    def test_raw_bytes_when_expect_json_false(self, mock_hub, monkeypatch):
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        mock_hub.download_bytes = b"PK\x03\x04fake-bytes"
        got = skillhub.api_get("/skills/a/b/download", {"format": "zip"}, expect_json=False)
        assert got == b"PK\x03\x04fake-bytes"

    def test_http_401_exits_2(self, mock_hub, monkeypatch, capsys):
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        mock_hub.detail_status = 401
        with pytest.raises(SystemExit) as ei:
            skillhub.api_get("/skills/a/b")
        assert ei.value.code == 2
        assert "未授权(401)" in capsys.readouterr().out

    def test_http_404_exits_1_with_status_text(self, mock_hub, monkeypatch, capsys):
        # 回归：通用 HTTP 错误统一退出码 1（状态码 ≥256 在 POSIX 上会被截断），消息仍含状态字样
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        mock_hub.detail_status = 404
        with pytest.raises(SystemExit) as ei:
            skillhub.api_get("/skills/a/b")
        assert ei.value.code == 1
        assert "HTTP 404" in capsys.readouterr().out

    def test_non_json_200_exits_1(self, mock_hub, monkeypatch, capsys):
        # 回归：HTTP 200 但响应体非 JSON → 优雅 _die，不再抛 JSONDecodeError
        monkeypatch.setenv("SKILLHUB_URL", mock_hub.url)
        mock_hub.detail_raw = b"<html>Bad Gateway</html>"
        with pytest.raises(SystemExit) as ei:
            skillhub.api_get("/skills/a/b")
        assert ei.value.code == 1
        assert "不是合法 JSON" in capsys.readouterr().out

    def test_connection_refused_exits_3(self, monkeypatch, capsys):
        monkeypatch.setenv("SKILLHUB_URL", "http://127.0.0.1:%d" % free_tcp_port())
        with pytest.raises(SystemExit) as ei:
            skillhub.api_get("/skills/a/b")
        assert ei.value.code == 3
        assert "无法连接服务器" in capsys.readouterr().out
