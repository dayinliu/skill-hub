"""Independent e2e tests for the deploy/perf/run-perf.ps1 write-iso loopback guard.

Strategy: copy run-perf.ps1 byte-identical into a throwaway perf dir in the
system temp folder (the script resolves its jmx/results paths from
$PSScriptRoot, so the repo workspace itself is never written to). JMeter and
JDK are faked with stub executables that record their whole command line into
a marker file (path handed over via an environment variable) and exit 0, so a
test can tell "jmeter was actually invoked" from "the guard refused to
start".

The jmeter stub must carry the same file name run-perf.ps1 resolves via
Join-Path <JMeterHome> 'bin\\jmeter.bat' (pwsh on Unix normalizes the
backslash, so both platforms see bin/jmeter.bat). Windows keeps the original
cmd batch stub; on POSIX a cmd batch cannot execute (Ubuntu 22.04 + pwsh 7.4
once failed 6 tests because of this), so the same-named file is written as an
LF #!/bin/sh stub that printf's its arguments into the same marker file and
is chmod'ed 0755.

PowerShell discovery: prefer pwsh (7+), fall back to Windows PowerShell 5.1;
if neither exists the whole class is skipped with an explanatory reason.
Only Python stdlib is used; no network and no production access.
"""
import ipaddress
import itertools
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
PS_SCRIPT = REPO_ROOT / "deploy" / "perf" / "run-perf.ps1"

PS_EXE = shutil.which("pwsh") or shutil.which("powershell")
SKIP_REASON = "本机既没有 pwsh 也没有 powershell.exe，无法运行 run-perf.ps1"

MARKER_ENV = "SKILLHUB_PERF_TEST_MARKER"

# Minimal cmd stub: append the received command line to the marker file, exit 0.
JMETER_BAT = "\r\n".join([
    "@echo off",
    '>>"%%%s%%" echo CALL %%*' % MARKER_ENV,
    "exit /b 0",
    "",
])

# POSIX 同名桩（语义与批处理桩一致：整条命令行追加进同一标记文件，退出 0）。
# 必须 LF 行尾、#!/bin/sh、可执行位 0755 —— pwsh(Unix) 会把 Join-Path
# ChildPath 里的 '\' 归一成 '/'，解析到的正是同名 bin/jmeter.bat，而 cmd
# 批处理在 POSIX 上无法执行（Ubuntu 22.04 + pwsh 7.4 曾因此 6 项失败）。
JMETER_SH = (
    "#!/bin/sh\n"
    "printf 'CALL %s\\n' \"$*\" >> \"$" + MARKER_ENV + "\"\n"
    "exit 0\n"
)


@unittest.skipUnless(PS_EXE, SKIP_REASON)
class PerfWriteIsoGuardTest(unittest.TestCase):
    """write-iso 计划只允许本机回环目标；read 计划不受该防护限制。"""

    maxDiff = None

    _seq = itertools.count(1)  # 每次运行一个独立标记文件（测试方法间互不串扰）

    @classmethod
    def setUpClass(cls):
        cls._tmp = tempfile.TemporaryDirectory(prefix="perf-guard-e2e-")
        cls.addClassCleanup(cls._tmp.cleanup)
        cls.root = Path(cls._tmp.name)

        cls.perf_dir = cls.root / "perf"
        cls.perf_dir.mkdir()
        shutil.copyfile(PS_SCRIPT, cls.perf_dir / "run-perf.ps1")  # byte-identical copy
        for plan in ("read", "write-iso"):
            src = REPO_ROOT / "deploy" / "perf" / ("perf-%s.jmx" % plan)
            dst = cls.perf_dir / ("perf-%s.jmx" % plan)
            if src.is_file():
                shutil.copyfile(src, dst)
            else:
                dst.write_text("<jmeterTestPlan/>\n", encoding="utf-8")

        cls.jmeter_home = cls.root / "jmeter"
        (cls.jmeter_home / "bin").mkdir(parents=True)
        if os.name == "nt":
            # Windows：保留原批处理桩（cmd 批处理，CRLF）。
            (cls.jmeter_home / "bin" / "jmeter.bat").write_text(
                JMETER_BAT, encoding="ascii"
            )
        else:
            # POSIX：同名文件写 sh 桩（LF、#!/bin/sh、printf 参数到同一标记
            # 文件、chmod 0755）。pwsh(Unix) 把 '\' 归一成分隔符，Join-Path
            # 解析到的正是这个同名 bin/jmeter.bat（容器探针已实证）。
            stub = cls.jmeter_home / "bin" / "jmeter.bat"
            with open(stub, "w", newline="\n", encoding="ascii") as fh:
                fh.write(JMETER_SH)
            os.chmod(stub, 0o755)
        cls.java_home = cls.root / "jdk"
        (cls.java_home / "bin").mkdir(parents=True)
        (cls.java_home / "bin" / "java.exe").write_bytes(b"")

    def _run(self, plan, base_url, allow_remote=False):
        marker = self.root / ("marker-%03d.txt" % next(PerfWriteIsoGuardTest._seq))
        cmd = [
            PS_EXE, "-NoProfile", "-NonInteractive", "-NoLogo",
            "-ExecutionPolicy", "Bypass", "-File", str(self.perf_dir / "run-perf.ps1"),
            "-Plan", plan, "-BaseUrl", base_url,
            "-JMeterHome", str(self.jmeter_home), "-JavaHome", str(self.java_home),
        ]
        if allow_remote:
            cmd.append("-AllowRemote")
        env = dict(os.environ)
        env[MARKER_ENV] = str(marker)
        env.pop("JMETER_HOME", None)
        env.pop("JAVA_HOME", None)
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              env=env, timeout=180)
        # PowerShell writes its console output in the OEM codepage; only ASCII
        # substrings are asserted on, so a replace-decode is sufficient.
        text = proc.stdout.decode("utf-8", errors="replace") + \
            proc.stderr.decode("utf-8", errors="replace")
        return proc.returncode, text, marker

    def _assert_jmeter_invoked(self, marker, expected_host_arg):
        self.assertTrue(marker.is_file(), "标记文件未生成：jmeter 未被调用（被防护拦截？）")
        text = marker.read_text(encoding="utf-8", errors="replace")
        self.assertIn(expected_host_arg, text)
        self.assertIn("-n", text)
        self.assertIn("-Jprotocol=", text)
        self.assertIn("-Jport=", text)

    # ---------- write-iso：回环目标放行 ----------

    def test_localhost_allowed(self):
        rc, out, marker = self._run("write-iso", "http://localhost:18081")
        self._assert_jmeter_invoked(marker, "-Jhost=localhost")

    def test_ipv4_loopback_allowed(self):
        rc, out, marker = self._run("write-iso", "http://127.0.0.1:18081")
        self._assert_jmeter_invoked(marker, "-Jhost=127.0.0.1")

    def test_ipv6_loopback_allowed(self):
        # PS 5.1 会把 ::1 规范化成 8 组长写（如 [0000:...:0001]），按 IP 语义断言
        rc, out, marker = self._run("write-iso", "http://[::1]:18081")
        self.assertTrue(marker.is_file(), "标记文件未生成：[::1] 被防护拦截")
        text = marker.read_text(encoding="utf-8", errors="replace")
        self.assertIn("-Jhost=", text)
        host_arg = text.split("-Jhost=", 1)[1].split(" ", 1)[0]
        self.assertTrue(ipaddress.ip_address(host_arg.strip("[]")).is_loopback, host_arg)

    def test_uppercase_localhost_allowed(self):
        rc, out, marker = self._run("write-iso", "http://LOCALHOST:18081")
        self.assertTrue(marker.is_file(), "标记文件未生成：大写 LOCALHOST 被防护拦截")
        text = marker.read_text(encoding="utf-8", errors="replace")
        self.assertIn("-Jhost=", text)
        self.assertIn("localhost", text.lower())

    # ---------- write-iso：非回环目标拒绝 ----------

    def test_doc_range_host_denied(self):
        rc, out, marker = self._run("write-iso", "http://203.0.113.10:18081")
        self.assertEqual(rc, 1)
        self.assertFalse(marker.exists(), "拒绝启动时不应调用 jmeter（标记文件不应生成）")
        self.assertIn("AllowRemote", out)  # 拒绝提示里应给出显式放行开关

    def test_doc_range_host_allowed_with_flag(self):
        rc, out, marker = self._run("write-iso", "http://203.0.113.10:18081", allow_remote=True)
        self._assert_jmeter_invoked(marker, "-Jhost=203.0.113.10")

    def test_loopback_lookalike_hostnames_denied(self):
        # 看似回环、实为可解析到任意外网地址的主机名，必须默认拒绝
        for url, host in (("http://127.evil.com:18081", "127.evil.com"),
                          ("http://127.0.0.1.evil.com:18081", "127.0.0.1.evil.com")):
            with self.subTest(url=url):
                rc, out, marker = self._run("write-iso", url)
                self.assertEqual(rc, 1)
                self.assertFalse(marker.exists(), "伪装回环主机名不应放行")
                self.assertIn(host, out)  # 拒绝信息回显目标 host
                self.assertIn("AllowRemote", out)

    # ---------- read 计划不受 write-iso 防护限制 ----------

    def test_read_plan_to_remote_not_blocked(self):
        rc, out, marker = self._run("read", "http://203.0.113.10:18081")
        self._assert_jmeter_invoked(marker, "-Jhost=203.0.113.10")
        self.assertNotIn("AllowRemote", out)  # read 计划不应出现 write-iso 红线文案


if __name__ == "__main__":
    unittest.main()
