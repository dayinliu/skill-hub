"""Independent tests for scripts/oss_export.py: unit + real-subprocess e2e.

The fake tokens used here are assembled at RUNTIME by string concatenation so
that this test source itself never contains a scanner-triggering literal
(neither a builtin pattern nor a repo denylist regex). Fixtures are built as
throwaway git repositories in the system temp dir and cleaned up afterwards.
Stdlib only, unittest.TestCase, no network and no production access.
"""
import importlib.util
import io
import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
SCRIPT = REPO_ROOT / "scripts" / "oss_export.py"

_spec = importlib.util.spec_from_file_location("oss_export_under_test", SCRIPT)
oss = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(oss)

RULES = oss.builtin_rules()


def _scan(text):
    return oss.scan_text(text, "sample.txt", RULES)


def _rule_names(text):
    return sorted({h["rule"] for h in _scan(text)})


# ---- 假令牌：全部运行时拼接，源码里不出现可命中的字面量 ----
FAKE_SHU = "shu_" + "a1b2c3d4e5f60718"          # -> skillhub-pat
FAKE_GHP = "ghp_" + "z" * 30                    # -> github-token
FAKE_AKIA = "AKIA" + "2" * 16                   # -> aws-access-key-id
FAKE_JWT = ".".join(["eyJ" + "B" * 12, "eyJ" + "C" * 12, "D" * 20])  # -> jwt
FAKE_OSSF = "OSSF-" + "x" * 12                  # 仅夹具拒绝清单命中，内置规则不认


def make_zip_bytes(members):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        for name, data in members.items():
            zf.writestr(name, data)
    return buf.getvalue()


def make_tar_bytes(members, mode):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode=mode) as tf:
        for name, data in members.items():
            payload = data.encode() if isinstance(data, str) else data
            info = tarfile.TarInfo(name)
            info.size = len(payload)
            tf.addfile(info, io.BytesIO(payload))
    return buf.getvalue()


class BuiltinPatternTest(unittest.TestCase):
    """每条内置规则：代表性令牌必须命中，近似占位值不得误报。"""

    def test_pem_blocks(self):
        for kind in ("RSA", "EC", "DSA", "OPENSSH", ""):
            text = "line1\n" + f"-----BEGIN {kind} PRIVATE KEY-----" + "\ntrailer"
            hits = _scan(text)
            self.assertEqual([h["rule"] for h in hits], ["pem-private-key"], kind)
            self.assertEqual(hits[0]["line"], 2)
        for safe in ("-----BEGIN CERTIFICATE-----", "-----BEGIN PUBLIC KEY-----",
                     "begin private key", "---- BEGIN PRIVATE KEY ----"):
            self.assertEqual(_scan(safe), [], safe)

    def test_github_tokens(self):
        for prefix in ("ghp_", "gho_", "ghu_", "ghs_", "ghr_"):
            self.assertEqual(_rule_names(prefix + "q" * 16), ["github-token"], prefix)
        self.assertEqual(_rule_names("ghp_" + "q" * 15), [])   # 不足 16 位
        self.assertEqual(_rule_names("ghx_" + "q" * 30), [])   # 前缀族外
        self.assertEqual(_rule_names("ghp_"), [])

    def test_aws_access_key(self):
        self.assertEqual(_rule_names("AKIA" + "2" * 16), ["aws-access-key-id"])
        self.assertEqual(_rule_names("AKIA" + "2" * 15), [])
        self.assertEqual(_rule_names("AKIA" + "a" * 16), [])   # 小写不匹配

    def test_google_api_key(self):
        self.assertEqual(_rule_names("AIza" + "d" * 35), ["google-api-key"])
        self.assertEqual(_rule_names("AIza" + "d" * 34), [])

    def test_slack_token(self):
        for prefix in ("xoxb-", "xoxp-", "xoxa-", "xoxr-", "xoxs-"):
            self.assertEqual(_rule_names(prefix + "e" * 10), ["slack-token"], prefix)
        self.assertEqual(_rule_names("xoxb-" + "e" * 9), [])

    def test_jwt(self):
        self.assertEqual(_rule_names(FAKE_JWT), ["jwt"])
        self.assertEqual(_rule_names("prefix " + FAKE_JWT + " suffix"), ["jwt"])
        two_segments = ".".join(["eyJ" + "B" * 12, "eyJ" + "C" * 12])
        self.assertEqual(_scan(two_segments), [])              # 缺第三段

    def test_gitlab_pat(self):
        self.assertEqual(_rule_names("glpat-" + "f" * 16), ["gitlab-pat"])
        self.assertEqual(_rule_names("glpat-" + "f" * 15), [])

    def test_openai_key(self):
        self.assertEqual(_rule_names("sk-" + "f" * 16), ["openai-api-key"])
        self.assertEqual(_rule_names("sk-" + "f" * 15), [])

    def test_skillhub_pat_vs_doc_placeholder(self):
        self.assertEqual(_rule_names(FAKE_SHU), ["skillhub-pat"])
        self.assertEqual(_rule_names("shu_" + "9" * 40), ["skillhub-pat"])
        # 文档占位类写法不算命中
        for weak in ("shu_xxx", "shu_ABC", "shu_0123456789abcde", "shu_"):
            self.assertEqual(_scan(weak), [], weak)
        # 16+ 字符中混入分隔符不满足纯字母数字连串
        self.assertEqual(_scan("shu_" + "a-b_c-d_e-f_g-h"), [])


class ScanBasicsTest(unittest.TestCase):
    def test_binary_content_skipped(self):
        blob = ("token " + FAKE_SHU + "\n").encode() + b"\x00\x01binary-ish"
        self.assertEqual(oss.scan_bytes(blob, "b.bin", RULES), [])
        self.assertEqual(len(oss.scan_bytes(blob, "b.bin", RULES, skip_binary=False)), 1)

    def test_hit_line_numbers_and_dedup(self):
        text = "a\nb " + FAKE_SHU + " c\n" + FAKE_SHU + "\n" + FAKE_SHU + " again " + FAKE_SHU
        hits = _scan(text)
        self.assertEqual([h["line"] for h in hits], [2, 3, 4])  # 同规则同行去重
        self.assertEqual({h["path"] for h in hits}, {"sample.txt"})

    def test_distinct_rules_same_line(self):
        text = FAKE_SHU + " and " + FAKE_GHP
        self.assertEqual(_rule_names(text), ["github-token", "skillhub-pat"])
        self.assertEqual(len(_scan(text)), 2)

    def test_hits_never_carry_secret_text(self):
        text = FAKE_SHU + "\n" + FAKE_AKIA
        for hit in _scan(text):
            self.assertEqual(set(hit), {"rule", "path", "line"})
            rendered = oss.format_hit_line(hit)
            self.assertNotIn(FAKE_SHU, rendered)
            self.assertNotIn(FAKE_AKIA, rendered)

    def test_scan_file_on_binary_tempfile(self):
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "blob.bin"
            p.write_bytes(b"\x00" + ("x" + FAKE_SHU).encode() + b"\xfe\xff")
            self.assertEqual(oss.scan_file(p, "blob.bin", RULES), [])


class ArchiveScanTest(unittest.TestCase):
    def test_zip_member_hit_and_clean(self):
        dirty = make_zip_bytes({"inner/token.txt": "value=" + FAKE_GHP + "\n"})
        hits = oss.scan_archive(dirty, "bundle.zip", RULES)
        self.assertEqual([h["rule"] for h in hits], ["github-token"])
        self.assertEqual(hits[0]["member"], "inner/token.txt")
        self.assertEqual(hits[0]["path"], "bundle.zip")
        clean = make_zip_bytes({"inner/readme.txt": "nothing to see\n"})
        self.assertEqual(oss.scan_archive(clean, "bundle.zip", RULES), [])

    def test_targz_member_hit(self):
        dirty = make_tar_bytes({"inner/data.txt": "key=" + FAKE_AKIA}, "w:gz")
        hits = oss.scan_archive(dirty, "bundle.tar.gz", RULES)
        self.assertEqual([h["rule"] for h in hits], ["aws-access-key-id"])
        self.assertEqual(hits[0]["member"], "inner/data.txt")

    def test_plain_tar_hit(self):
        dirty = make_tar_bytes({"x.txt": FAKE_SHU}, "w")
        hits = oss.scan_archive(dirty, "bundle.tar", RULES)
        self.assertEqual([h["rule"] for h in hits], ["skillhub-pat"])
        self.assertEqual(hits[0]["member"], "x.txt")

    def test_broken_zip_falls_back_to_text_scan(self):
        payload = b"not really a zip, but it embeds " + FAKE_GHP.encode()
        hits = oss.scan_archive(payload, "broken.zip", RULES)
        self.assertEqual([h["rule"] for h in hits], ["github-token"])
        self.assertNotIn("member", hits[0])

    def test_zip_binary_member_skipped(self):
        data = make_zip_bytes({"blob.bin": b"\x00" + FAKE_GHP.encode()})
        self.assertEqual(oss.scan_archive(data, "bundle.zip", RULES), [])

    def test_oversized_zip_member(self):
        big = b"\x00" * (oss.MAX_ARCHIVE_MEMBER_SIZE + 1)
        hits = oss.scan_archive(make_zip_bytes({"big.bin": big}), "big.zip", RULES)
        self.assertEqual([h["rule"] for h in hits], ["oversized-archive-member"])
        self.assertEqual(hits[0]["member"], "big.bin")

    def test_oversized_targz_member(self):
        big = b"\x00" * (oss.MAX_ARCHIVE_MEMBER_SIZE + 1)
        hits = oss.scan_archive(make_tar_bytes({"big.bin": big}, "w:gz"), "big.tar.gz", RULES)
        self.assertEqual([h["rule"] for h in hits], ["oversized-archive-member"])
        self.assertEqual(hits[0]["member"], "big.bin")


class ExclusionTest(unittest.TestCase):
    def test_default_exclusions(self):
        for rel in ("tasks/internal/notes.md", "tasks/", ".github/workflows/deploy.yml",
                    "scripts/oss-denylist.txt", "tasks\\win-style.md", "/tasks/leading.md"):
            self.assertTrue(oss.is_excluded(rel), rel)
        for rel in ("tasklists.md", ".github/workflows/ci.yml",
                    "scripts/oss_export.py", "docs/guide.md", ""):
            self.assertFalse(oss.is_excluded(rel), rel)

    def test_filter_export_files_shape(self):
        files = ["docs/b.md", "README.md", "tasks/x.md", "docs/a.md",
                 ".github/workflows/deploy.yml"]
        included, excluded = oss.filter_export_files(files)
        self.assertEqual(included, ["README.md", "docs/a.md", "docs/b.md"])
        self.assertEqual(excluded, [".github/workflows/deploy.yml", "tasks/x.md"])
        self.assertEqual(oss.filter_export_files(["r.md", "r.md"])[0], ["r.md"])  # 去重

    def test_denylist_file_must_not_leak_into_export_set(self):
        with self.assertRaises(ValueError):
            oss.filter_export_files(["keep.txt", "private-dl.txt"],
                                    denylist_rel_paths=["private-dl.txt"])
        # 内置拒绝清单路径本就被默认排除，不触发泄漏保护
        included, excluded = oss.filter_export_files(["keep.txt", "scripts/oss-denylist.txt"])
        self.assertEqual(included, ["keep.txt"])
        self.assertIn("scripts/oss-denylist.txt", excluded)


class CmdAdminCleanupExclusionTest(unittest.TestCase):
    """回归：server/cmd/admincleanup/ 整目录默认排除，其他 server/cmd/ 路径保留。"""

    def test_admincleanup_tree_excluded_by_default(self):
        for rel in (
            "server/cmd/admincleanup/main.go",
            "server/cmd/admincleanup/wipe.go",
            "server/cmd/admincleanup/internal/store.go",
            "server/cmd/admincleanup/README.md",
            "server/cmd/admincleanup/assets/notes.txt",
            "server\\cmd\\admincleanup\\main.go",      # Windows 风格分隔符
            "/server/cmd/admincleanup/main.go",        # 前导斜杠
        ):
            with self.subTest(rel=rel):
                self.assertTrue(oss.is_excluded(rel), rel)

    def test_other_cmd_paths_preserved(self):
        for rel in (
            "server/cmd/adminreset/main.go",
            "server/cmd/apiserver/main.go",
            "server/cmd/admincleanupx/main.go",        # 目录名前缀陷阱：非 admincleanup 目录
            "server/cmd/admincleanup-old/main.go",     # 带后缀的兄弟目录
            "server/cmd/admin/main.go",
            "server/internal/cleanup/admin.go",
            "server/cmd.go",
        ):
            with self.subTest(rel=rel):
                self.assertFalse(oss.is_excluded(rel), rel)

    def test_filter_export_files_routes_cmd_files(self):
        files = ["server/cmd/admincleanup/main.go",
                 "server/cmd/apiserver/main.go",
                 "server/main.go",
                 "server/cmd/admincleanup/internal/store.go"]
        included, excluded = oss.filter_export_files(files)
        self.assertEqual(included, ["server/cmd/apiserver/main.go", "server/main.go"])
        self.assertEqual(excluded, ["server/cmd/admincleanup/internal/store.go",
                                    "server/cmd/admincleanup/main.go"])


class DenylistTest(unittest.TestCase):
    def _write(self, td, text, name="dl.txt"):
        p = Path(td) / name
        p.write_bytes(text.encode("utf-8-sig"))  # 带 BOM，验证 utf-8-sig 读取
        return p

    def test_load_rules_skips_comments_and_blanks(self):
        with tempfile.TemporaryDirectory() as td:
            p = self._write(td, "# comment\n\nOSSF-[A-Za-z0-9]{8,}\n  \nsecond-rule-\n")
            rules = oss.load_denylist([p])
            self.assertEqual([n for n, _ in rules], ["denylist:3", "denylist:5"])
            self.assertTrue(rules[0][1].match(FAKE_OSSF))

    def test_bad_regex_and_missing_file(self):
        with tempfile.TemporaryDirectory() as td:
            with self.assertRaises(ValueError):
                oss.load_denylist([self._write(td, "([unclosed\n")])
            with self.assertRaises(ValueError):
                oss.load_denylist([Path(td) / "missing.txt"])

    def test_custom_rule_extends_builtin(self):
        with tempfile.TemporaryDirectory() as td:
            rules = RULES + oss.load_denylist([self._write(td, "OSSF-[A-Za-z0-9]{8,}\n")])
            hits = oss.scan_text(FAKE_OSSF, "x.txt", rules)
            self.assertEqual({h["rule"] for h in hits}, {"denylist:1"})


class OutDirValidationTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.repo = Path(self._tmp.name) / "repo"
        (self.repo / "docs").mkdir(parents=True)
        (self.repo / "README.md").write_text("hi\n", encoding="utf-8")

    def test_out_inside_repo_rejected(self):
        for out in (self.repo, self.repo / "sub", self.repo / "docs" / "deep"):
            with self.subTest(out=str(out)), self.assertRaises(ValueError):
                oss.validate_out_dir(out, self.repo)

    def test_out_nonempty_rejected(self):
        out = Path(self._tmp.name) / "out"
        out.mkdir()
        (out / "existing.txt").write_text("keep\n", encoding="utf-8")
        with self.assertRaises(ValueError):
            oss.validate_out_dir(out, self.repo)
        self.assertEqual((out / "existing.txt").read_text(encoding="utf-8"), "keep\n")

    def test_out_file_rejected(self):
        out = Path(self._tmp.name) / "afile"
        out.write_text("x\n", encoding="utf-8")
        with self.assertRaises(ValueError):
            oss.validate_out_dir(out, self.repo)

    def test_out_missing_or_empty_ok(self):
        oss.validate_out_dir(Path(self._tmp.name) / "not-yet", self.repo)
        empty = Path(self._tmp.name) / "empty"
        empty.mkdir()
        oss.validate_out_dir(empty, self.repo)


class CheckExportDirTest(unittest.TestCase):
    def test_clean_dir_passes(self):
        with tempfile.TemporaryDirectory() as td:
            d = Path(td)
            (d / "README.md").write_text("clean\n", encoding="utf-8")
            (d / "sub").mkdir()
            (d / "sub" / "a.txt").write_text("ok\n", encoding="utf-8")
            files, hits = oss.check_export_dir(d, RULES)
            self.assertEqual(files, ["README.md", "sub/a.txt"])
            self.assertEqual(hits, [])

    def test_forbidden_and_leaky_content_flagged(self):
        with tempfile.TemporaryDirectory() as td:
            d = Path(td)
            (d / "tasks").mkdir()
            (d / "tasks" / "n.md").write_text("x\n", encoding="utf-8")
            (d / "scripts").mkdir()
            (d / "scripts" / "oss-denylist.txt").write_text("x\n", encoding="utf-8")
            (d / "leak.txt").write_text("tok=" + FAKE_GHP + "\n", encoding="utf-8")
            files, hits = oss.check_export_dir(d, RULES)
            rules = {h["rule"] for h in hits}
            self.assertEqual(rules, {"forbidden-excluded-path", "github-token"})
            self.assertEqual(len([h for h in hits if h["rule"] == "forbidden-excluded-path"]), 2)
            for hit in hits:
                self.assertNotIn(FAKE_GHP, oss.format_hit_line(hit))

    def test_missing_dir_raises(self):
        with tempfile.TemporaryDirectory() as td:
            with self.assertRaises(ValueError):
                oss.check_export_dir(Path(td) / "nope", RULES)


class OssExportE2ETest(unittest.TestCase):
    """以 subprocess 真实运行 scripts/oss_export.py（cwd 指向临时 git 仓库）。"""

    maxDiff = None

    @classmethod
    def setUpClass(cls):
        cls._root = tempfile.TemporaryDirectory(prefix="oss-export-e2e-")
        cls.addClassCleanup(cls._root.cleanup)
        cls.base = Path(cls._root.name)
        cls.clean_repo = cls._make_repo("clean-repo", dirty=False)
        cls.dirty_repo = cls._make_repo("dirty-repo", dirty=True)

    @classmethod
    def _git(cls, cwd, *args):
        proc = subprocess.run(["git", *args], cwd=str(cwd),
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        if proc.returncode != 0:
            raise RuntimeError("git %s failed: %s" % (" ".join(args),
                                                      proc.stderr.decode(errors="replace")))

    @classmethod
    def _make_repo(cls, name, dirty):
        repo = cls.base / name
        for sub in ("app", "docs", "tasks/internal", ".github/workflows", "scripts"):
            (repo / sub).mkdir(parents=True)
        (repo / "README.md").write_text("# sample\n\nclean sample workspace.\n", encoding="utf-8")
        (repo / "app" / "main.py").write_text("VALUE = 42\n", encoding="utf-8")
        (repo / "docs" / "guide.md").write_text("# guide\n\nplain words only.\n", encoding="utf-8")
        (repo / ".gitignore").write_text("ignored*\nresults/\n", encoding="utf-8")
        (repo / "ignored-secret.txt").write_text("git-ignored content\n", encoding="utf-8")
        (repo / "tasks" / "internal" / "notes.md").write_text("internal notes\n", encoding="utf-8")
        (repo / ".github" / "workflows" / "deploy.yml").write_text("on: push\n", encoding="utf-8")
        (repo / "scripts" / "oss-denylist.txt").write_text(
            "# fixture denylist\nOSSF-[A-Za-z0-9]{8,}\n", encoding="utf-8")
        (repo / "assets.bin").write_bytes(b"\x00\x01\x02plain bytes\xfe\xff")
        (repo / "clean.zip").write_bytes(make_zip_bytes({"clean.txt": "clean archive body\n"}))
        cls._git(repo, "init", "-q")
        cls._git(repo, "config", "user.email", "tester@example.invalid")
        cls._git(repo, "config", "user.name", "export-e2e")
        cls._git(repo, "add", "-A")
        cls._git(repo, "commit", "-q", "-m", "fixture")
        # 已跟踪但随后从工作区删除的文件（索引仍在）
        (repo / "doomed.txt").write_text("will be deleted\n", encoding="utf-8")
        cls._git(repo, "add", "doomed.txt")
        cls._git(repo, "commit", "-q", "-m", "add doomed")
        (repo / "doomed.txt").unlink()
        # 未跟踪且未被忽略的新文件（工作区快照应包含）
        (repo / "untracked-new.txt").write_text("fresh untracked file\n", encoding="utf-8")
        if dirty:
            (repo / "custom").mkdir()
            (repo / "docs" / "leak.txt").write_text("token = " + FAKE_SHU + "\n", encoding="utf-8")
            (repo / "custom" / "ossf.txt").write_text("id = " + FAKE_OSSF + "\n", encoding="utf-8")
            (repo / "bundle.zip").write_bytes(
                make_zip_bytes({"inner/secret.txt": "value=" + FAKE_GHP + "\n"}))
            (repo / "bundle.tar.gz").write_bytes(
                make_tar_bytes({"inner/data.txt": "key=" + FAKE_AKIA}, "w:gz"))
        return repo

    def _run(self, repo, extra):
        proc = subprocess.run([sys.executable, str(SCRIPT)] + list(extra), cwd=str(repo),
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
        # 脚本把 stdout/stderr 重配置为 utf-8，中文断言可靠
        return (proc.returncode,
                proc.stdout.decode("utf-8", errors="replace"),
                proc.stderr.decode("utf-8", errors="replace"))

    def _denylist(self, repo):
        return str(repo / "scripts" / "oss-denylist.txt")

    def test_clean_export_byte_identical_and_exclusions(self):
        out = self.base / "export-clean"
        report = self.base / "reports" / "clean-export.json"
        rc, out_text, err = self._run(self.clean_repo, [
            "--out", str(out), "--denylist", self._denylist(self.clean_repo),
            "--report", str(report)])
        self.assertEqual(rc, 0, "stderr=%s stdout=%s" % (err, out_text))
        expected = {".gitignore", "README.md", "app/main.py", "docs/guide.md",
                    "assets.bin", "clean.zip", "untracked-new.txt"}
        actual = {p.relative_to(out).as_posix() for p in out.rglob("*") if p.is_file()}
        self.assertEqual(actual, expected)
        for rel in expected:  # 逐字节一致
            self.assertEqual((out / rel).read_bytes(), (self.clean_repo / rel).read_bytes(), rel)
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertEqual(data["mode"], "export")
        self.assertTrue(data["clean"])
        self.assertEqual(data["fileCount"], len(expected))
        for rel in ("tasks/internal/notes.md", ".github/workflows/deploy.yml",
                    "scripts/oss-denylist.txt"):
            self.assertIn(rel, data["excluded"])

    def test_clean_scan_only_writes_nothing(self):
        report = self.base / "reports" / "clean-scan.json"
        rc, out_text, err = self._run(self.clean_repo, [
            "--scan-only", "--denylist", self._denylist(self.clean_repo),
            "--report", str(report)])
        self.assertEqual(rc, 0, err)
        self.assertIn("0 命中", out_text)
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertEqual(data["mode"], "scan-only")
        self.assertTrue(data["clean"])
        self.assertEqual(data["hits"], [])
        self.assertEqual(data["fileCount"], data["candidateCount"])

    def test_dirty_export_refused_and_report_redacted(self):
        out = self.base / "export-dirty"
        report = self.base / "reports" / "dirty-export.json"
        rc, out_text, err = self._run(self.dirty_repo, [
            "--out", str(out), "--denylist", self._denylist(self.dirty_repo),
            "--report", str(report)])
        self.assertEqual(rc, 2, "stderr=%s stdout=%s" % (err, out_text))
        self.assertFalse(out.exists())  # 拒绝导出时不写出任何文件
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertFalse(data["clean"])
        rules = {h["rule"] for h in data["hits"]}
        self.assertIn("skillhub-pat", rules)
        self.assertIn("github-token", rules)
        self.assertIn("aws-access-key-id", rules)
        self.assertTrue(any(r.startswith("denylist:") for r in rules))
        paths = {h["path"] for h in data["hits"]}
        self.assertIn("docs/leak.txt", paths)
        self.assertIn("bundle.zip", paths)
        self.assertIn("bundle.tar.gz", paths)
        self.assertIn("custom/ossf.txt", paths)
        members = {h.get("member") for h in data["hits"]}
        self.assertIn("inner/secret.txt", members)
        self.assertIn("inner/data.txt", members)
        # 报告与终端输出绝不含令牌原文
        raw = report.read_text(encoding="utf-8")
        for secret in (FAKE_SHU, FAKE_GHP, FAKE_AKIA, FAKE_OSSF):
            self.assertNotIn(secret, raw)
            self.assertNotIn(secret, out_text)
            self.assertNotIn(secret, err)

    def test_dirty_scan_only_also_refused(self):
        rc, out_text, err = self._run(self.dirty_repo, [
            "--scan-only", "--denylist", self._denylist(self.dirty_repo)])
        self.assertEqual(rc, 2, err)
        self.assertIn("拒绝导出", out_text)

    def test_out_nonempty_refused_without_deletion(self):
        out = self.base / "export-occupied"
        out.mkdir()
        sentinel = out / "keepme.txt"
        sentinel.write_text("precious\n", encoding="utf-8")
        rc, out_text, err = self._run(self.clean_repo, ["--out", str(out)])
        self.assertEqual(rc, 1, err)
        self.assertEqual(sentinel.read_text(encoding="utf-8"), "precious\n")
        self.assertEqual([p.name for p in out.iterdir()], ["keepme.txt"])
        self.assertIn("非空", err)

    def test_out_inside_repo_refused(self):
        out = self.clean_repo / "nested-out"
        rc, out_text, err = self._run(self.clean_repo, ["--out", str(out)])
        self.assertEqual(rc, 1, err)
        self.assertFalse(out.exists())
        self.assertIn("仓库目录内", err)

    def test_check_passes_on_valid_export(self):
        out = self.base / "export-checkme"
        rc, _, err = self._run(self.clean_repo, ["--out", str(out)])
        self.assertEqual(rc, 0, err)
        report = self.base / "reports" / "check-clean.json"
        rc, out_text, err = self._run(self.clean_repo, [
            "--check", str(out), "--denylist", self._denylist(self.clean_repo),
            "--report", str(report)])
        self.assertEqual(rc, 0, err)
        self.assertIn("复验通过", out_text)
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertEqual(data["mode"], "check")
        self.assertTrue(data["clean"])
        self.assertEqual(data["fileCount"], 7)

    def test_check_flags_forbidden_paths_and_leaks(self):
        d = self.base / "check-crafted"
        (d / "tasks").mkdir(parents=True)
        (d / "tasks" / "n.md").write_text("x\n", encoding="utf-8")
        (d / "leak.txt").write_text("tok=" + FAKE_GHP + "\n", encoding="utf-8")
        report = self.base / "reports" / "check-crafted.json"
        rc, out_text, err = self._run(self.clean_repo, ["--check", str(d), "--report", str(report)])
        self.assertEqual(rc, 2, err)
        data = json.loads(report.read_text(encoding="utf-8"))
        rules = {h["rule"] for h in data["hits"]}
        self.assertIn("forbidden-excluded-path", rules)
        self.assertIn("github-token", rules)
        self.assertNotIn(FAKE_GHP, json.dumps(data))

    def test_check_missing_dir_and_no_mode_are_param_errors(self):
        rc, _, err = self._run(self.clean_repo, ["--check", str(self.base / "missing-dir")])
        self.assertEqual(rc, 1, err)
        rc, _, err = self._run(self.clean_repo, [])
        self.assertEqual(rc, 1, err)
        self.assertIn("--out", err)


class CmdExclusionE2ETest(unittest.TestCase):
    """端到端回归（独立临时 git 仓库）：admincleanup 整目录不进导出，
    其他 server/cmd/ 目录保留且逐字节一致，--check 拦截误混入的 admincleanup。"""

    maxDiff = None

    # 虚构标记串：仅用于证明 admincleanup 内容未泄入导出，非真实敏感串
    ADMINCLEANUP_MARKER = "ADMINCLEANUP-INTERNAL-ONLY"

    @classmethod
    def setUpClass(cls):
        cls._root = tempfile.TemporaryDirectory(prefix="oss-export-cmd-")
        cls.addClassCleanup(cls._root.cleanup)
        cls.base = Path(cls._root.name)
        cls.repo = cls._make_repo()

    @classmethod
    def _git(cls, cwd, *args):
        proc = subprocess.run(["git", *args], cwd=str(cwd),
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        if proc.returncode != 0:
            raise RuntimeError("git %s failed: %s" % (" ".join(args),
                                                      proc.stderr.decode(errors="replace")))

    @classmethod
    def _make_repo(cls):
        repo = cls.base / "cmd-repo"
        for sub in ("server/cmd/adminreset", "server/cmd/apiserver",
                    "server/cmd/admincleanup/internal", "server/cmd/admincleanupx"):
            (repo / sub).mkdir(parents=True)
        (repo / "README.md").write_text("# cmd fixture\n\nplain words only.\n", encoding="utf-8")
        (repo / "server" / "cmd" / "adminreset" / "main.go").write_text(
            "package main\n\n// public admin reset entry\nfunc main() {}\n", encoding="utf-8")
        (repo / "server" / "cmd" / "apiserver" / "main.go").write_text(
            "package main\n\n// public api server\nfunc main() {}\n", encoding="utf-8")
        (repo / "server" / "cmd" / "admincleanupx" / "main.go").write_text(
            "package main\n\n// sibling dir must survive\nfunc main() {}\n", encoding="utf-8")
        (repo / "server" / "cmd" / "admincleanup" / "main.go").write_text(
            "package main\n\n// " + cls.ADMINCLEANUP_MARKER + "\nfunc main() {}\n",
            encoding="utf-8")
        (repo / "server" / "cmd" / "admincleanup" / "internal" / "store.go").write_text(
            "package internal\n\n// " + cls.ADMINCLEANUP_MARKER + "\n", encoding="utf-8")
        cls._git(repo, "init", "-q")
        cls._git(repo, "config", "user.email", "tester@example.invalid")
        cls._git(repo, "config", "user.name", "cmd-exclusion-e2e")
        cls._git(repo, "add", "-A")
        cls._git(repo, "commit", "-q", "-m", "fixture")
        return repo

    def _run(self, repo, extra):
        proc = subprocess.run([sys.executable, str(SCRIPT)] + list(extra), cwd=str(repo),
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
        return (proc.returncode,
                proc.stdout.decode("utf-8", errors="replace"),
                proc.stderr.decode("utf-8", errors="replace"))

    def test_scan_only_excludes_admincleanup_keeps_other_cmd(self):
        report = self.base / "reports" / "cmd-scan.json"
        rc, out_text, err = self._run(self.repo, ["--scan-only", "--report", str(report)])
        self.assertEqual(rc, 0, "stderr=%s stdout=%s" % (err, out_text))
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertTrue(data["clean"])
        self.assertEqual(data["fileCount"], 4)  # README + 3 个非 admincleanup cmd 文件
        for rel in ("server/cmd/admincleanup/main.go",
                    "server/cmd/admincleanup/internal/store.go"):
            self.assertIn(rel, data["excluded"], rel)
        for rel in ("server/cmd/adminreset/main.go", "server/cmd/apiserver/main.go",
                    "server/cmd/admincleanupx/main.go"):
            self.assertNotIn(rel, data["excluded"], rel)

    def test_export_drops_admincleanup_and_keeps_other_cmd_bytes(self):
        out = self.base / "export-cmd"
        report = self.base / "reports" / "cmd-export.json"
        rc, out_text, err = self._run(self.repo, [
            "--out", str(out), "--report", str(report)])
        self.assertEqual(rc, 0, "stderr=%s stdout=%s" % (err, out_text))
        actual = {p.relative_to(out).as_posix() for p in out.rglob("*") if p.is_file()}
        self.assertEqual(actual, {
            "README.md",
            "server/cmd/adminreset/main.go",
            "server/cmd/apiserver/main.go",
            "server/cmd/admincleanupx/main.go",
        })
        for rel in ("server/cmd/adminreset/main.go", "server/cmd/apiserver/main.go",
                    "server/cmd/admincleanupx/main.go"):  # 逐字节一致
            self.assertEqual((out / rel).read_bytes(), (self.repo / rel).read_bytes(), rel)
        for p in out.rglob("*"):  # admincleanup 内容绝不泄入导出
            if p.is_file():
                self.assertNotIn(self.ADMINCLEANUP_MARKER.encode(), p.read_bytes(),
                                 str(p))
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertTrue(data["clean"])
        self.assertEqual(data["fileCount"], 4)
        for rel in ("server/cmd/admincleanup/main.go",
                    "server/cmd/admincleanup/internal/store.go"):
            self.assertIn(rel, data["excluded"], rel)

    def test_check_rejects_mixed_in_admincleanup(self):
        d = self.base / "check-mixed"
        (d / "server" / "cmd" / "apiserver").mkdir(parents=True)
        (d / "server" / "cmd" / "admincleanup").mkdir(parents=True)
        (d / "README.md").write_text("# clean\n", encoding="utf-8")
        (d / "server" / "cmd" / "apiserver" / "main.go").write_text(
            "package main\n\n// public api server\nfunc main() {}\n", encoding="utf-8")
        (d / "server" / "cmd" / "admincleanup" / "main.go").write_text(
            "package main\n\n// " + self.ADMINCLEANUP_MARKER + "\nfunc main() {}\n",
            encoding="utf-8")
        report = self.base / "reports" / "cmd-check-mixed.json"
        rc, out_text, err = self._run(self.repo, ["--check", str(d), "--report", str(report)])
        self.assertEqual(rc, 2, "stderr=%s stdout=%s" % (err, out_text))
        self.assertIn("复验未通过", out_text)
        data = json.loads(report.read_text(encoding="utf-8"))
        self.assertFalse(data["clean"])
        # 唯一命中必须是针对 admincleanup 的禁用路径，且不回显原文
        self.assertEqual(len(data["hits"]), 1, data["hits"])
        hit = data["hits"][0]
        self.assertEqual(hit["rule"], "forbidden-excluded-path")
        self.assertEqual(hit["path"], "server/cmd/admincleanup/main.go")
        self.assertIn("forbidden-excluded-path", out_text)
        self.assertNotIn(self.ADMINCLEANUP_MARKER, out_text)
        self.assertNotIn(self.ADMINCLEANUP_MARKER, json.dumps(data))

    def test_check_passes_without_admincleanup(self):
        d = self.base / "check-ok"
        (d / "server" / "cmd" / "adminreset").mkdir(parents=True)
        (d / "README.md").write_text("# clean\n", encoding="utf-8")
        (d / "server" / "cmd" / "adminreset" / "main.go").write_text(
            "package main\n\n// public admin reset entry\nfunc main() {}\n", encoding="utf-8")
        rc, out_text, err = self._run(self.repo, ["--check", str(d)])
        self.assertEqual(rc, 0, "stderr=%s stdout=%s" % (err, out_text))
        self.assertIn("复验通过", out_text)


if __name__ == "__main__":
    unittest.main()
