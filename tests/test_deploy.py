# -*- coding: utf-8 -*-
"""B1 失败回归测试：deploy/deploy.sh 的挂载目录与 HTTPS 部署契约（标准库 unittest）。

被测对象：deploy/deploy.sh（B1 缺陷已修复，本套件保留为部署契约的常驻回归测试）。

回归点（B1）：
  1. 从仓库根执行 ``bash deploy/deploy.sh`` 时，数据目录必须建在 Compose 实际
     挂载的 ``deploy/data``（ volumes ``./data:/data`` 相对 docker-compose.yml
     解析），而不是仓库根的 ``data/``；且必须对该实际挂载目录 chown 1000:1000
     （容器内以 uid 1000 运行）。
  2. 健康探测必须打 HTTPS：``https://localhost:<WEB_PORT>/api/v1/healthz``
     （nginx 在 WEB_PORT 终结 TLS，宿主机并不存在明文 HTTP 端口）。
  3. 成功提示必须是 ``https://``；健康检查失败时不得跑隔离验收，并提示查看
     docker compose logs。

测试方式：把 deploy.sh 复制进临时目录模拟仓库，从仓库根执行；伪造
docker/curl/chown/sleep 与 acceptance-iso.sh 注入 PATH 前端 —— 无真实部署、
无网络访问、无宿主机权限变更。Windows 只用 Git for Windows 的
usr/bin/bash.exe（真 MSYS bash）：System32/WindowsApps 的 bash.exe 是 WSL
启动器（execvpe /bin/bash failed），bin/bash.exe 是登录包装器（/etc/profile
重排 PATH，usr/bin 的真 curl/chown/sleep 会盖过伪命令），一律排除。
POSIX(Linux) 原生兼容。

运行：python -B -m unittest discover -s tests -p test_deploy.py
"""

import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
DEPLOY_SH = REPO_ROOT / "deploy" / "deploy.sh"

TAG = "v9.9.9-b1test"
WEB_PORT = "8090"  # 自定义端口，验证端口被正确串进探测与提示
EXPECTED_HEALTH_URL = f"https://localhost:{WEB_PORT}/api/v1/healthz"

# ---------------------------------------------------------------- 伪可执行 --

FAKE_ACCEPT = """#!/usr/bin/env bash
# 伪隔离验收：只记录被调用与收到的 IMAGE，绝不触碰真实环境。
printf 'ISO-ACCEPT-RAN\\n' >> "$FAKE_ACCEPT_LOG"
printf 'IMAGE=%s\\n' "${IMAGE:-}" >> "$FAKE_ACCEPT_LOG"
"""

FAKE_DOCKER = """#!/usr/bin/env bash
printf 'cmd: %s\\n' "$*" >> "$FAKE_DOCKER_LOG"
printf 'cwd: %s\\n' "$PWD" >> "$FAKE_DOCKER_LOG"
echo "env: TAG=${TAG:-} WEB_PORT=${WEB_PORT:-}" >> "$FAKE_DOCKER_LOG"
exit 0
"""

FAKE_CURL = """#!/usr/bin/env bash
printf 'curl: %s\\n' "$*" >> "$FAKE_CURL_LOG"
if [ "${FAKE_CURL_MODE:-ok}" = "fail" ]; then
  exit 7
fi
printf '{"ok":true}\\n'
exit 0
"""

# 只记录、不真改权限：把每个非选项参数解析为 owner/path 并记绝对路径。
FAKE_CHOWN = """#!/usr/bin/env bash
owner=""
for a in "$@"; do
  case "$a" in
    -*) continue ;;
  esac
  if [ -z "$owner" ]; then
    owner="$a"
    continue
  fi
  case "$a" in
    /*) p="$a" ;;
    *) p="$PWD/$a" ;;
  esac
  printf 'owner=%s path=%s\\n' "$owner" "$p" >> "$FAKE_CHOWN_LOG"
done
exit 0
"""

FAKE_SLEEP = """#!/usr/bin/env bash
printf 'sleep: %s\\n' "$*" >> "$FAKE_SLEEP_LOG"
exit 0
"""

# 仅 Windows 夹具注入：MSYS 每次拉起进程开销大，deploy.sh 的 60 轮健康探测
# 会把失败用例拖到分钟级。伪 seq 把轮数缩到 6 —— 仍是"多轮重试后耗尽"，
# 耗尽→退出码 3 的失败语义不变（重试轮数本身不在断言范围内）。Linux 不注入。
FAKE_SEQ = """#!/usr/bin/env bash
printf '%s\\n' 1 2 3 4 5 6
"""


# ---------------------------------------------------------------- 工具函数 --

def _is_wsl_bash(p):
    """System32 与 WindowsApps 下的 bash.exe 都是 WSL 启动器：把脚本丢进 WSL
    执行，Windows 临时目录下直接报 execvpe /bin/bash failed，必须排除。"""
    try:
        rp = str(Path(p).resolve())
    except OSError:
        rp = str(p)
    rp = rp.replace("\\", "/").lower()
    winroot = (
        os.environ.get("SystemRoot", r"C:\Windows")
        .replace("\\", "/")
        .lower()
        .rstrip("/")
    )
    if winroot and rp.startswith(winroot + "/"):
        return True
    return "microsoft/windowsapps/" in rp


def _bash_from_git():
    """从 git.exe 所在目录向上推断 Git for Windows 的 usr/bin/bash.exe。

    git.exe 常见于 <git>/cmd、<git>/mingw64/bin、<git>/bin、<git>/usr/bin，
    对应的真 bash 固定在 <git>/usr/bin/bash.exe。
    """
    git = shutil.which("git")
    if not git:
        return None
    try:
        gp = Path(git).resolve()
    except OSError:
        return None
    for anc in list(gp.parents)[:6]:
        cand = anc / "usr" / "bin" / "bash.exe"
        if cand.is_file() and not _is_wsl_bash(cand):
            return str(cand)
    return None


def _find_bash():
    """定位 bash：POSIX 下 PATH 优先（原行为不变）；Windows 只认 Git for
    Windows 的 usr/bin/bash.exe —— 排除 WSL 启动器，也不选 bin/bash.exe
    登录包装器（会重排 PATH 使伪命令夹具失效），优先从 git.exe 推断。"""
    found = shutil.which("bash")
    if os.name != "nt":
        return found  # POSIX(Linux)：与原实现一致
    bash = _bash_from_git()  # Windows 优先：git.exe 所在目录推断
    if bash:
        return bash
    cands = [
        r"C:\Program Files\Git\usr\bin\bash.exe",
        r"C:\Program Files (x86)\Git\usr\bin\bash.exe",
    ]
    la = os.environ.get("LOCALAPPDATA")
    if la:
        cands.append(
            str(Path(la) / "Programs" / "Git" / "usr" / "bin" / "bash.exe")
        )
    for cand in cands:
        if os.path.isfile(cand) and not _is_wsl_bash(cand):
            return cand
    # 最后退路：PATH 里的 bash，仅当恰好是 usr/bin 布局的 MSYS 家族 bash
    # （usr/bin/bin 双层布局不存在 PATH 重排）；WSL 启动器一律拒绝。
    if found and not _is_wsl_bash(found):
        bp = Path(found).resolve()
        if (
            bp.parent.name.lower() == "bin"
            and bp.parent.parent.name.lower() == "usr"
        ):
            return found
    return None


def _git_usr_bin():
    """Git for Windows 的 <git>/usr/bin（grep/seq/mkdir 等外部命令所在）。"""
    if os.name != "nt":
        return None  # POSIX 系统 PATH 自带这些工具，保持原行为
    bash = _find_bash()
    if not bash:
        return None
    bp = Path(bash).resolve()
    if bp.parent.name.lower() == "bin" and bp.parent.parent.name.lower() == "usr":
        return str(bp.parent)  # bash 本就在 <git>/usr/bin（我们的选法）
    cand = bp.parent.parent / "usr" / "bin"
    if cand.is_dir():
        return str(cand)
    return None


def _norm(p):
    """把 Windows(D:/x、D:\\x) 与 MSYS(/d/x) 路径归一成可比较形式。"""
    p = str(p).replace("\\", "/").rstrip("/")
    m = re.match(r"^([A-Za-z]):/(.+)$", p)
    if m:
        return (m.group(1) + "/" + m.group(2)).lower()
    m = re.match(r"^/([A-Za-z])/(.+)$", p)  # MSYS 盘符映射，仅单字母段
    if m:
        return (m.group(1) + "/" + m.group(2)).lower()
    return p.lower()


def _text(proc):
    return proc.stdout.decode("utf-8", "replace") + proc.stderr.decode(
        "utf-8", "replace"
    )


# ---------------------------------------------------------------- 测试夹具 --

class DeployRun:
    """临时仓库 + 伪可执行环境；run_deploy() 执行真实 deploy.sh 并收集证据。"""

    def __init__(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="skillhub-deploy-b1-"))
        self.repo = self.tmp / "repo"
        (self.repo / "deploy").mkdir(parents=True)
        shutil.copy(DEPLOY_SH, self.repo / "deploy" / "deploy.sh")
        self._write_script(
            self.repo / "deploy" / "acceptance-iso.sh", FAKE_ACCEPT
        )
        self.bin_dir = self.tmp / "fakebin"
        self.bin_dir.mkdir()
        for name, body in (
            ("docker", FAKE_DOCKER),
            ("curl", FAKE_CURL),
            ("chown", FAKE_CHOWN),
            ("sleep", FAKE_SLEEP),
        ):
            self._write_script(self.bin_dir / name, body)
        if os.name == "nt":  # 仅 Windows：伪 seq 缩短 60 轮重试（见 FAKE_SEQ）
            self._write_script(self.bin_dir / "seq", FAKE_SEQ)
        self.docker_log = self.tmp / "docker.log"
        self.curl_log = self.tmp / "curl.log"
        self.chown_log = self.tmp / "chown.log"
        self.sleep_log = self.tmp / "sleep.log"
        self.accept_log = self.tmp / "accept.log"

    @staticmethod
    def _write_script(path, body):
        # newline="\n"：MSYS bash 对 CRLF 脚本会报 shebang 错误
        with open(path, "w", newline="\n", encoding="utf-8") as fh:
            fh.write(body)
        os.chmod(path, 0o755)

    def _bash_env(self, curl_mode):
        env = os.environ.copy()
        entries = [str(self.bin_dir)]
        gub = _git_usr_bin()
        if gub:
            entries.append(gub)
        entries.append(env.get("PATH", os.defpath))
        env["PATH"] = os.pathsep.join(entries)
        env["FAKE_CURL_MODE"] = curl_mode
        for var, log in (
            ("FAKE_DOCKER_LOG", self.docker_log),
            ("FAKE_CURL_LOG", self.curl_log),
            ("FAKE_CHOWN_LOG", self.chown_log),
            ("FAKE_SLEEP_LOG", self.sleep_log),
            ("FAKE_ACCEPT_LOG", self.accept_log),
        ):
            env[var] = str(log).replace("\\", "/")
        return env

    def run_deploy(self, curl_mode="ok"):
        """从临时仓库根执行 bash deploy/deploy.sh TAG WEB_PORT。"""
        bash = _find_bash()
        if not bash:
            raise unittest.SkipTest(
                "本机没有 bash（需要 Git for Windows 或 POSIX shell）"
            )
        return subprocess.run(
            [bash, "deploy/deploy.sh", TAG, WEB_PORT],
            cwd=str(self.repo),
            env=self._bash_env(curl_mode),
            capture_output=True,
            timeout=300,
        )

    def read_log(self, log):
        try:
            return log.read_text(encoding="utf-8", errors="replace")
        except OSError:
            return ""

    def curl_urls(self):
        urls = []
        for line in self.read_log(self.curl_log).splitlines():
            for tok in line.split():
                if "://" in tok:
                    urls.append(tok)
        return urls

    def chown_entries(self):
        out = []
        for line in self.read_log(self.chown_log).splitlines():
            m = re.match(r"owner=(\S+) path=(.+)$", line)
            if m:
                out.append((m.group(1), m.group(2)))
        return out

    def cleanup(self):
        shutil.rmtree(self.tmp, ignore_errors=True)


class DeployB1TestBase(unittest.TestCase):
    def setUp(self):
        if not DEPLOY_SH.is_file():
            self.fail(f"找不到被测脚本 {DEPLOY_SH}")
        self.fx = DeployRun()
        self.addCleanup(self.fx.cleanup)


# ------------------------------------------------------- 契约（单元）级断言 --


class DeployScriptMountContractTest(DeployB1TestBase):
    """数据目录必须建在 Compose 实际挂载点 deploy/data 并赋正确属主。"""

    def test_root_run_creates_data_at_compose_mount_dir_only(self):
        proc = self.fx.run_deploy()
        out = _text(proc)
        mount_dir = self.fx.repo / "deploy" / "data"
        self.assertTrue(
            mount_dir.is_dir(),
            f"实际挂载目录 deploy/data 未被创建；stdout/stderr:\n{out}",
        )
        self.assertFalse(
            (self.fx.repo / "data").exists(),
            "从仓库根执行时在仓库根错误创建了 data/（Compose 实挂 deploy/data）",
        )
        dlog = self.fx.read_log(self.fx.docker_log)
        self.assertIn("compose up", dlog, "未执行 docker compose up")
        self.assertIn(f"TAG={TAG}", dlog, "TAG 未传入 docker compose up")
        self.assertIn(f"WEB_PORT={WEB_PORT}", dlog, "WEB_PORT 未传入 compose")

    def test_mount_dir_chowned_to_uid_1000(self):
        self.fx.run_deploy()
        entries = self.fx.chown_entries()
        self.assertTrue(entries, "deploy.sh 完全没有调用 chown")
        # Git Bash 会把临时目录映射成 /tmp/...，绝对路径无法跨侧直接比较，
        # 改用全局唯一的临时目录名作锚做尾部匹配。
        want_tail = _norm(f"{self.fx.tmp.name}/repo/deploy/data")
        root_tail = _norm(f"{self.fx.tmp.name}/repo/data")
        hit = [
            e
            for e in entries
            if e[0] == "1000:1000" and _norm(e[1]).endswith(want_tail)
        ]
        stray_root = [
            e for e in entries if _norm(e[1]).endswith(root_tail)
        ]
        self.assertFalse(
            stray_root,
            f"chown 打到了仓库根 data/ 而非 deploy/data；chown 记录: {entries}",
        )
        self.assertTrue(
            hit,
            f"没有对实际挂载目录 deploy/data 执行 chown 1000:1000；chown 记录: {entries}",
        )


# ------------------------------------------------- 工作流（e2e）级断言 --


class DeployScriptE2EWorkflowTest(DeployB1TestBase):
    """健康探测协议/端口、验收门禁与完成提示，全链路走一遍真实脚本。"""

    def test_health_probe_is_https_localhost_on_web_port(self):
        self.fx.run_deploy()
        urls = self.fx.curl_urls()
        self.assertTrue(urls, "健康检查从未发起 curl 探测")
        self.assertEqual(
            urls[0],
            EXPECTED_HEALTH_URL,
            f"健康探测必须打 {EXPECTED_HEALTH_URL}"
            f"（nginx 在 WEB_PORT 终结 TLS，明文 HTTP 不存在）；实际探测: {urls}",
        )
        # 本机无凭据探测的两个硬性前提：绕过一切代理（--noproxy '*'，防止
        # 宿主机代理劫持 localhost 探测）+ 跳过自签证书校验（-k…，站点证书
        # 通常不含 localhost）。缺任一，探测都会在真实服务器上假失败。
        probe_lines = [
            ln
            for ln in self.fx.read_log(self.fx.curl_log).splitlines()
            if ln.startswith("curl:")
        ]
        self.assertTrue(probe_lines, "curl 日志为空，无法核对探测参数")
        tokens = probe_lines[0].split()[1:]  # 去掉日志前缀 'curl:'
        self.assertIn(
            "--noproxy",
            tokens,
            f"健康探测未带 --noproxy（会被宿主代理劫持）: {probe_lines[0]}",
        )
        self.assertIn(
            "*",
            tokens,
            f"--noproxy 未显式给 '*'（禁用一切代理）: {probe_lines[0]}",
        )
        self.assertTrue(
            any(t == "-k" or t.startswith("-k") for t in tokens),
            f"健康探测未跳过证书校验（-k）: {probe_lines[0]}",
        )

    def test_success_runs_isolated_acceptance(self):
        proc = self.fx.run_deploy(curl_mode="ok")
        self.assertEqual(
            proc.returncode,
            0,
            f"健康检查通过后应部署成功退出 0；输出:\n{_text(proc)}",
        )
        accept_log = self.fx.read_log(self.fx.accept_log)
        self.assertIn(
            "ISO-ACCEPT-RAN",
            accept_log,
            "成功路径没有调用 acceptance-iso.sh（一次性隔离验收）",
        )
        # 验收必须复用刚部署的 app 镜像（IMAGE=skill-hub-app:<TAG>）跑在独立
        # 数据卷上，而不是另起镜像或打到宿主机端口的生产库（历史教训见
        # deploy.sh 注释）。
        self.assertIn(
            f"IMAGE=skill-hub-app:{TAG}",
            accept_log,
            f"隔离验收未收到 IMAGE=skill-hub-app:{TAG}；验收日志:\n{accept_log}",
        )

    def test_failure_skips_acceptance_and_hints_logs(self):
        proc = self.fx.run_deploy(curl_mode="fail")
        out = _text(proc)
        self.assertNotEqual(
            proc.returncode, 0, "健康检查 60 轮全失败却以 0 退出"
        )
        self.assertNotIn(
            "ISO-ACCEPT-RAN",
            self.fx.read_log(self.fx.accept_log),
            "健康检查失败仍然跑了隔离验收",
        )
        self.assertIn("服务未就绪", out, "失败时缺少『服务未就绪』提示")
        self.assertIn("logs", out, "失败提示未指引查看 docker compose logs")

    def test_success_hint_is_https(self):
        proc = self.fx.run_deploy()
        out = _text(proc)
        hint_lines = [ln for ln in out.splitlines() if "访问" in ln]
        self.assertTrue(hint_lines, f"成功输出缺少访问提示；stdout:\n{out}")
        hint = hint_lines[0]
        self.assertIn("https://", hint, f"完成提示不是 https: {hint!r}")
        self.assertIn(f":{WEB_PORT}", hint, f"提示未带端口号 {WEB_PORT}: {hint!r}")
        self.assertNotIn(
            "http://", hint, f"提示仍含明文 http://（应为纯 https）: {hint!r}"
        )


class FindBashWindowsTest(unittest.TestCase):
    """_find_bash 选择器回归：Windows 不得选中 WSL 启动器或 bin 登录包装器。

    两种历史翻车方式：
    - System32/WindowsApps 的 bash.exe（WSL 启动器）→ execvpe /bin/bash failed；
    - Git 的 bin/bash.exe（登录包装器，/etc/profile 重排 PATH）→ fakebin 前端
      被 usr/bin 的真 curl/chown/sleep 盖掉，测试隔离失效。
    """

    @unittest.skipIf(os.name != "nt", "仅 Windows 存在 WSL/bin 启动器问题")
    def test_find_bash_never_picks_wsl_or_bin_wrapper(self):
        bash = _find_bash()
        if bash is None:
            self.skipTest("本机没有可用的 Git for Windows / MSYS bash")
        bp = Path(bash).resolve()
        self.assertTrue(bp.is_file(), f"选中的 bash 不存在: {bash}")
        self.assertFalse(
            _is_wsl_bash(bash), f"_find_bash 选中了 WSL 启动器: {bash}"
        )
        self.assertEqual(
            bp.parent.name.lower(),
            "bin",
            f"选中的 bash 不在 bin/ 目录下: {bash}",
        )
        self.assertEqual(
            bp.parent.parent.name.lower(),
            "usr",
            f"选中的 bash 不是 usr/bin 布局（应为 <git>/usr/bin/bash.exe）: {bash}",
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)
