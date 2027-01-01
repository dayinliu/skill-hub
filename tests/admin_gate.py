#!/usr/bin/env python3
"""skill-hub 唯一环境管理员工单的本机 T3 门禁适配脚本（仅使用 Python 标准库）。

用法：
    python tests/admin_gate.py unit       # U01 Go 全测、U02 Web 单测+构建、U03 CLI pytest
    python tests/admin_gate.py journey    # B01 Playwright 全量（隔离自定义端口 + 预置管理员）
    python tests/admin_gate.py deploy     # D01/D02 真实隔离 Docker 镜像与 SQLite 挂载实测
    python tests/admin_gate.py metrics    # M01 低压接口实测、M02 覆盖率、M03 变异测试

约定：
- 兼容 Windows(Git Bash) 与 Linux；不包含任何本机绝对路径；工具链由调用方按
  environment.md 在 PATH 前置（node 与 go/bin）。若 PATH 未前置但同工单 toolchain
  目录相邻可探测（相对 go 可执行文件位置推导 GOPATH/GOCACHE 与 node 目录）。
- 所有临时数据库、随机测试凭据、空闲端口、临时 Docker 卷均位于系统临时目录，
  结束时清理；不读取部署凭据、不访问生产、不修改仓库源码。
- 每个用例均以实测命令输出/接口响应为证据；任何失败（含已知缺陷回归）退出非零。
- 环境变量 T3_TEST_REPORT 指向 JSON 报告文件时，按用例 id 合并写入
  {"cases":[{"id","status","detail","evidence"}...],"metrics":{...}}；否则输出到 stdout。
- 命令原始输出的关键片段随证据记录（截断保留尾部）；随机生成的测试口令不回显/不记录。
"""
import argparse
import concurrent.futures
import json
import math
import os
import platform
import random
import re
import secrets
import shutil
import socket
import sqlite3
import stat
import statistics
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
import zipfile
from datetime import datetime, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
IS_WINDOWS = os.name == "nt"
GO_TEST_TIMEOUT = 600


# ------------------------------------------------------------------ 基础工具


def log(msg):
    print(f"[admin-gate] {msg}", file=sys.stderr, flush=True)


def rand_hex(n=8):
    return secrets.token_hex(n)


def rand_password(tag="Pw"):
    """每次运行动态生成满足后端 ≥8 位校验的临时口令（不落日志）。"""
    return f"{tag}-{secrets.token_hex(10)}"


def rand_user(prefix="gate"):
    return f"{prefix}{secrets.token_hex(4)}"


def _toolchain_root():
    go = shutil.which("go")
    if not go:
        return None
    # <toolchain>/go/bin/go -> <toolchain>（仅相对路径推导，不硬编码本机目录）
    return Path(go).resolve().parent.parent.parent


def rm_tree(path):
    """递归删除临时目录；Windows 上 git 对象等只读文件先清只读位再删，失败重试。"""
    path = Path(path)

    def _onexc(func, p, exc):
        try:
            os.chmod(p, stat.S_IWRITE | stat.S_IREAD)
            func(p)
        except OSError:
            pass

    for _ in range(6):
        if not path.exists():
            return
        try:
            if sys.version_info >= (3, 12):
                shutil.rmtree(path, onexc=_onexc)
            else:
                shutil.rmtree(path, onerror=_onexc)
        except OSError:
            pass
        if not path.exists():
            return
        time.sleep(1)


def scratch_dir(prefix):
    """创建本次运行的自有临时目录并返回（结束后由调用方删除）。

    部分 Windows 主机策略会拒绝对系统 %TEMP% 的 go 构建产物/覆盖率文件写入，
    而工单 toolchain 目录可写；因此优先尝试 toolchain 根目录（由 go 可执行文件
    位置相对推导），不可写时回退系统临时目录。所有落盘文件均在结束时清理。
    """
    candidates = []
    explicit = os.environ.get("SKILLHUB_GATE_SCRATCH")
    if explicit:
        candidates.append(Path(explicit))
    root = _toolchain_root()
    if root is not None:
        candidates.append(root)
    candidates.append(Path(tempfile.gettempdir()))
    for base in candidates:
        try:
            base.mkdir(parents=True, exist_ok=True)
            return Path(tempfile.mkdtemp(prefix=prefix, dir=str(base)))
        except OSError:
            continue
    raise RuntimeError("no writable scratch directory available")


def _env_set_ci(env, key, value):
    """大小写不敏感地设置环境变量（Windows 下环境变量名不区分大小写）。"""
    for k in list(env.keys()):
        if k.upper() == key.upper():
            del env[k]
    env[key] = value


def go_tmp_env(env, scratch_root):
    """为 Go 子进程准备可写临时目录（BUG-0-1）。

    受限主机策略可能禁止写入系统 %TEMP%，导致 go test / go build 创建
    work dir 时报 Access is denied。这里基于本次运行的 scratch 目录显式
    设置 GOTMPDIR，并同步 TMP/TEMP（Go 构建、Go 测试内的 os.TempDir()/
    t.TempDir() 以及它们派生的子进程同样使用可写目录）。目录随本次运行的
    scratch 树一并清理，不硬编码任何本机路径。
    """
    tmp = Path(scratch_root) / "tmp"
    tmp.mkdir(parents=True, exist_ok=True)
    out = dict(env)
    _env_set_ci(out, "GOTMPDIR", str(tmp))
    _env_set_ci(out, "TMP", str(tmp))
    _env_set_ci(out, "TEMP", str(tmp))
    return out


def _find_toolchain():
    """按 environment.md 推导工具链环境：优先 PATH，其次相对 go 路径探测。"""
    env = dict(os.environ)
    go = shutil.which("go")
    root = None
    if go:
        gbin = Path(go).resolve().parent
        root = gbin.parent.parent  # <toolchain>/go/bin/go -> <toolchain>
    else:
        # 无法从 PATH 找到时，尝试从同目录常见布局探测无需硬编码路径：仅当
        # 调用方把 toolchain 放在父级约定位置时才可能命中（可选项，失败保持原样）。
        root = None

    if root is not None:
        if not env.get("GOPATH") and (root / "gopath").is_dir():
            env["GOPATH"] = str(root / "gopath")
        if not env.get("GOCACHE") and (root / "gocache").is_dir():
            env["GOCACHE"] = str(root / "gocache")
        go_bin = root / "go" / "bin"
        if not go and ((go_bin / "go.exe").exists() or (go_bin / "go").exists()):
            env["PATH"] = str(go_bin) + os.pathsep + env.get("PATH", "")
        if not shutil.which("node"):
            nodes = sorted(root.glob("node-*"))
            for cand in nodes:
                if (cand / "node.exe").exists() or (cand / "bin" / "node").exists():
                    node_dir = cand if (cand / "node.exe").exists() else cand / "bin"
                    env["PATH"] = str(node_dir) + os.pathsep + env.get("PATH", "")
                    break
    return env


def run_cmd(cmd, cwd=None, env=None, timeout=300, stdin_text=None):
    """执行命令并合并 stdout/stderr；返回 rc/输出/耗时，不抛异常。"""
    start = time.time()
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(cwd) if cwd else None,
            env=env,
            input=stdin_text,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
        )
        rc, out = proc.returncode, proc.stdout or ""
    except subprocess.TimeoutExpired as exc:
        rc = -9
        out = (exc.stdout or "") if isinstance(exc.stdout, str) else ""
        out += f"\n[timeout after {timeout}s]"
    except FileNotFoundError as exc:
        rc, out = 127, f"command not found: {exc}"
    except OSError as exc:
        rc, out = 126, f"failed to run: {exc}"
    return {"rc": rc, "out": out, "duration_s": round(time.time() - start, 3), "cmd": cmd}


def tail(text, n=2500):
    text = text or ""
    return text if len(text) <= n else text[-n:]


def npm_cmd():
    npm = shutil.which("npm")
    if not npm:
        return None
    if IS_WINDOWS and npm.lower().endswith((".cmd", ".bat")):
        return ["cmd.exe", "/c", npm]
    return [npm]


def write_report(new_cases, new_metrics, extra_top=None):
    """把本次运行用例与指标合并写入 T3_TEST_REPORT（若设置），否则打印。"""
    report_path = os.environ.get("T3_TEST_REPORT")
    report = {"cases": [], "metrics": {}}
    if report_path and Path(report_path).is_file():
        try:
            existing = json.loads(Path(report_path).read_text(encoding="utf-8"))
            if isinstance(existing, dict):
                report["cases"] = list(existing.get("cases") or [])
                report["metrics"] = dict(existing.get("metrics") or {})
                for k, v in existing.items():
                    if k not in ("cases", "metrics") and k not in report:
                        report[k] = v
        except (OSError, ValueError):
            pass
    merged = {c.get("id"): c for c in report["cases"] if isinstance(c, dict)}
    for case in new_cases:
        merged[case["id"]] = case
    report["cases"] = [merged[k] for k in sorted(merged)]
    report["metrics"].update(new_metrics or {})
    if extra_top:
        report.update(extra_top)
    report["updated_at"] = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    payload = json.dumps(report, ensure_ascii=False, indent=2)
    if report_path:
        target = Path(report_path)
        target.parent.mkdir(parents=True, exist_ok=True)
        tmp = target.with_name(target.name + f".{os.getpid()}.tmp")
        tmp.write_text(payload, encoding="utf-8")
        os.replace(tmp, target)
        print(f"[admin-gate] report written to {target}")
        summary = {"cases": [{"id": c["id"], "status": c["status"]} for c in report["cases"]],
                   "metrics": {k: report["metrics"].get(k) for k in ("errorRate", "p95", "coverage", "PIT", "critical") if k in report["metrics"]}}
        print(json.dumps(summary, ensure_ascii=False))
    else:
        # Windows 管道/重定向下 stdout 可能是 GBK，payload 中的非 GBK 字符（如 µ）
        # 会触发 UnicodeEncodeError；预检编码并在必要时以 UTF-8 字节输出。
        enc = getattr(sys.stdout, "encoding", None) or "utf-8"
        try:
            payload.encode(enc)
            print(payload)
        except (UnicodeEncodeError, LookupError):
            buf = getattr(sys.stdout, "buffer", None)
            if buf is not None:
                sys.stdout.flush()
                buf.write((payload + "\n").encode("utf-8"))
                buf.flush()
            else:
                print(payload.encode("unicode_escape").decode("ascii"))


def make_case(case_id, checks, detail_pass, detail_fail_prefix="failed checks"):
    """由子检查列表生成用例；checks: [{"name","ok","detail","critical"(可选)}]"""
    failed = [c for c in checks if not c.get("ok")]
    status = "pass" if not failed else "fail"
    detail = detail_pass if status == "pass" else f"{detail_fail_prefix}: " + "; ".join(
        f"{c['name']}({c.get('detail','')[:200]})" for c in failed)
    return {
        "id": case_id,
        "status": status,
        "detail": detail,
        "evidence": {"checks": checks, "failed_count": len(failed)},
    }


def check(name, ok, detail="", critical=True):
    return {"name": name, "ok": bool(ok), "detail": str(detail)[:600], "critical": bool(critical)}


# ------------------------------------------------------------------ HTTP 辅助


class Api:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.opener = urllib.request.build_opener()

    def request(self, method, path, payload=None, headers=None, timeout=30, raw=None, ctype=None):
        h = {k: v for k, v in (headers or {}).items()}
        body = None
        if raw is not None:
            body = raw
            if ctype:
                h.setdefault("Content-Type", ctype)
        elif payload is not None:
            body = json.dumps(payload).encode("utf-8")
            h.setdefault("Content-Type", "application/json")
        req = urllib.request.Request(self.base + path, data=body, method=method, headers=h)
        try:
            with self.opener.open(req, timeout=timeout) as resp:
                return resp.status, resp.headers, resp.read()
        except urllib.error.HTTPError as exc:
            return exc.code, exc.headers, exc.read()
        except Exception as exc:  # 连接失败等
            return 0, {}, str(exc).encode("utf-8")

    def json(self, method, path, payload=None, headers=None, timeout=30):
        status, hdrs, raw = self.request(method, path, payload, headers, timeout)
        try:
            body = json.loads(raw.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            body = None
        return status, hdrs, body, raw

    def cookie(self, headers):
        vals = headers.get_all("Set-Cookie") if hasattr(headers, "get_all") else None
        if vals is None:
            raw = headers.get("Set-Cookie") if headers else None
            vals = [raw] if raw else []
        for item in vals:
            m = re.search(r"skillhub_sid=([^;,\s]+)", item or "")
            if m:
                return m.group(1)
        return None

    def login(self, username, password, remember=False):
        status, hdrs, body, _ = self.json("POST", "/api/v1/auth/login",
                                          {"username": username, "password": password, "remember": remember})
        return status, body, self.cookie(hdrs)

    def register(self, username, password):
        status, hdrs, body, _ = self.json("POST", "/api/v1/auth/register",
                                          {"username": username, "password": password})
        return status, body, self.cookie(hdrs)


def cookie_hdr(sid):
    return {"Cookie": f"skillhub_sid={sid}"}


def bearer_hdr(tok):
    return {"Authorization": f"Bearer {tok}"}


def wait_http(url, timeout=60, interval=0.4):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=3) as resp:
                if resp.status == 200:
                    return True
        except Exception as exc:  # noqa: BLE001
            last = exc
        time.sleep(interval)
    return False


def free_port():
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


# ------------------------------------------------------------------ unit


REQUIRED_GO_TESTS = [
    "TestEnsureBootstrapAdmin",
    "TestCreateUserNeverAdmin",
    "TestAdminOperations",
    "TestAdminAccessControl",
    "TestRegisterConcurrentOnlyUsersNoPrivilege",
    "TestBootstrapAdminStartupSyncAndSquatProtection",
    "TestBootstrapAdminDemotesOldAdminsRevokesCredentials",
    "TestBootstrapAdminConflictDoesNotTakeOverAtAPI",
    "TestRegChangePasswordEndpoint",
    "TestRegAdminPATReadsPrivateSkill",
]


def run_u01(env):
    res = run_cmd(["go", "test", "./...", "-count=1", "-json"], cwd=REPO / "server", env=env, timeout=GO_TEST_TIMEOUT)
    test_results = {}
    failed_tests = []
    packages = {}
    non_json = []
    for line in res["out"].splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except ValueError:
            non_json.append(line)
            continue
        action = ev.get("Action")
        test = ev.get("Test")
        pkg = ev.get("Package", "")
        if test:
            if action in ("pass", "fail", "skip"):
                test_results.setdefault(test, action)
                if action == "fail":
                    failed_tests.append(f"{pkg}:{test}")
        elif pkg and action in ("pass", "fail", "skip"):
            packages[pkg] = action
    missing = [t for t in REQUIRED_GO_TESTS if test_results.get(t) != "pass"]
    passed_n = sum(1 for v in test_results.values() if v == "pass")
    failed_n = sum(1 for v in test_results.values() if v == "fail")
    ok = res["rc"] == 0 and not failed_tests and not missing and passed_n > 0
    detail = (f"go test ./... rc={res['rc']} tests_passed={passed_n} failed={failed_n} "
              f"required_ok={len(REQUIRED_GO_TESTS) - len(missing)}/{len(REQUIRED_GO_TESTS)}")
    gotmp = env.get("GOTMPDIR")
    gotmp_ok = bool(gotmp) and Path(gotmp).is_dir()
    checks = [
        check("go_full_suite_and_required_tests", ok, detail),
        check("go_writable_gotmpdir", gotmp_ok, f"GOTMPDIR set={bool(gotmp)} dir_ok={gotmp_ok}"),
    ]
    ev = {
        "command": "go test ./... -count=1 -json",
        "cwd": "server",
        "exit_code": res["rc"],
        "duration_s": res["duration_s"],
        "tests_passed": passed_n,
        "tests_failed": failed_n,
        "gotmpdir_configured": gotmp_ok,
        "packages": packages,
        "required_tests": {t: test_results.get(t, "missing") for t in REQUIRED_GO_TESTS},
        "failed_tests": failed_tests[:40],
        "missing_required": missing,
        "output_tail": tail(res["out"], 1500),
    }
    return make_case("U01", checks, detail, "Go 全测未通过"), ev


def run_u02(env):
    npm = npm_cmd()
    if not npm:
        c = check("npm_available", False, "npm not found in PATH")
        return make_case("U02", [c], "", "Web 单测与构建未通过"), {"checks": [c]}
    unit = run_cmd(npm + ["run", "test:unit"], cwd=REPO / "web", env=env, timeout=600)
    build = run_cmd(npm + ["run", "build"], cwd=REPO / "web", env=env, timeout=600)
    m_tests = re.search(r"Tests\s+(\d+)\s+passed", unit["out"])
    m_files = re.search(r"Test Files\s+(\d+)\s+passed", unit["out"])
    m_fail = re.search(r"Tests\s+(\d+)\s+failed", unit["out"])
    checks = [
        check("web_unit_tests", unit["rc"] == 0 and not m_fail,
              f"rc={unit['rc']} files_pass={m_files.group(1) if m_files else '?'} "
              f"tests_pass={m_tests.group(1) if m_tests else '?'}",
              critical=True),
        check("web_build", build["rc"] == 0, f"rc={build['rc']}", critical=True),
    ]
    ev = {
        "unit": {"command": "npm run test:unit", "exit_code": unit["rc"], "duration_s": unit["duration_s"],
                 "files_passed": m_files.group(1) if m_files else None,
                 "tests_passed": m_tests.group(1) if m_tests else None,
                 "output_tail": tail(unit["out"], 1200)},
        "build": {"command": "npm run build", "exit_code": build["rc"], "duration_s": build["duration_s"],
                  "output_tail": tail(build["out"], 800)},
    }
    return make_case("U02", checks, f"vitest {m_tests.group(1) if m_tests else '?'} passed; vite build ok"), ev


def run_u03(env):
    res = run_cmd([sys.executable, "-m", "pytest", "-q"], cwd=REPO / "cli", env=env, timeout=600)
    m = re.search(r"(\d+)\s+passed", res["out"])
    failed = re.search(r"(\d+)\s+failed", res["out"])
    passed_n = int(m.group(1)) if m else 0
    ok = res["rc"] == 0 and not failed and passed_n > 0
    c = check("cli_pytest", ok, f"rc={res['rc']} passed={passed_n} failed={failed.group(1) if failed else 0}")
    ev = {"command": f"{Path(sys.executable).name} -m pytest -q", "cwd": "cli", "exit_code": res["rc"],
          "duration_s": res["duration_s"], "passed": passed_n,
          "failed": int(failed.group(1)) if failed else 0, "output_tail": tail(res["out"], 1500)}
    return make_case("U03", [c], f"pytest {passed_n} passed"), ev


def cmd_unit():
    env = _find_toolchain()
    scratch = scratch_dir("skillhub-gate-unit-")
    cases, evidence = [], {}
    try:
        env = go_tmp_env(env, scratch)
        for fn, cid in ((run_u01, "U01"), (run_u02, "U02"), (run_u03, "U03")):
            try:
                case, ev = fn(env)
            except Exception as exc:  # noqa: BLE001
                case = {"id": cid, "status": "fail", "detail": f"runner exception: {exc}", "evidence": {"error": str(exc)}}
                ev = {"error": str(exc)}
            case["evidence"].update(ev)
            cases.append(case)
            evidence[cid] = ev
            log(f"{cid}: {case['status']} - {case['detail']}")
    finally:
        rm_tree(scratch)
    write_report(cases, {})
    return 0 if all(c["status"] == "pass" for c in cases) else 1


# ------------------------------------------------------------------ journey


def cmd_journey():
    env = _find_toolchain()
    checks = []
    node = shutil.which("node")
    if not node:
        checks.append(check("node_available", False, "node not found in PATH"))
    cli = REPO / "web" / "node_modules" / "@playwright" / "test" / "cli.js"
    if not cli.exists():
        checks.append(check("playwright_cli_present", False, "node_modules/@playwright/test/cli.js missing"))
    api_port = free_port()
    web_port = free_port()
    while web_port == api_port:
        web_port = free_port()
    admin_user = rand_user("wtadmin")
    admin_pw = rand_password("Adm")
    scratch = scratch_dir("skillhub-gate-journey-")
    env = go_tmp_env(env, scratch)
    env.update({
        "SKILLHUB_E2E_API_PORT": str(api_port),
        "SKILLHUB_E2E_WEB_PORT": str(web_port),
        "SKILLHUB_E2E_ADMIN_USERNAME": admin_user,
        "SKILLHUB_E2E_ADMIN_PASSWORD": admin_pw,
    })
    env.pop("SKILLHUB_E2E_DATA_DIR", None)
    result = None
    try:
        if not [c for c in checks if not c["ok"]]:
            cmd = [node, str(cli), "test", "--reporter=list"]
            res = run_cmd(cmd, cwd=REPO / "web", env=env, timeout=1200)
            result = res
            m_pass = re.search(r"(\d+)\s+passed", res["out"])
            m_fail = re.search(r"(\d+)\s+failed", res["out"])
            m_skip = re.search(r"(\d+)\s+skipped", res["out"])
            m_flaky = re.search(r"(\d+)\s+flaky", res["out"])
            passed_n = int(m_pass.group(1)) if m_pass else 0
            failed_n = int(m_fail.group(1)) if m_fail else 0
            ok = res["rc"] == 0 and failed_n == 0 and passed_n > 0
            checks.append(check("playwright_full_suite", ok,
                                f"rc={res['rc']} passed={passed_n} failed={failed_n} "
                                f"skipped={m_skip.group(1) if m_skip else 0}",
                                critical=True))
    finally:
        rm_tree(scratch)
    case = make_case("B01", checks, "Playwright 全量通过（预置管理员真实登录 + 普通用户权限边界）", "Playwright 未通过")
    ev = {
        "ports": {"api": api_port, "web": web_port},
        "isolated_from_18080": api_port != 18080,
        "bootstrap_admin_configured": True,
        "command": "node node_modules/@playwright/test/cli.js test --reporter=list",
        "exit_code": result["rc"] if result else None,
        "duration_s": result["duration_s"] if result else None,
        "output_tail": tail(result["out"], 4000) if result else "",
    }
    case["evidence"].update(ev)
    log(f"B01: {case['status']} - {case['detail']}")
    write_report([case], {})
    return 0 if case["status"] == "pass" else 1


# ------------------------------------------------------------------ deploy（Docker）


def docker_cmd(*args, timeout=180, env=None):
    return run_cmd(["docker", *args], cwd=REPO, env=env, timeout=timeout)


def build_seeder(tmp_root, env=None):
    """复制 server 到临时目录并编译 seeder 辅助（使用项目内部包造旧库/冲突数据）。"""
    src = tmp_root / "server-src"
    shutil.copytree(REPO / "server", src)
    seed_dir = src / "cmd" / "gateseed"
    seed_dir.mkdir(parents=True, exist_ok=True)
    seed_main = r'''package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"skillhub/internal/auth"
	"skillhub/internal/model"
	"skillhub/internal/store"
)

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "gateseed:", err)
		os.Exit(1)
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: gateseed <cmd> ...")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "seed-legacy":
		// seed-legacy <dataDir> <adminUser> <adminPass> <user2> <user2Pass> <skill> <sid> <token>
		if len(os.Args) != 10 {
			must(fmt.Errorf("seed-legacy expects 8 args"))
		}
		dataDir, adminUser, adminPass, user2, user2Pass, skill, sid, tok :=
			os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6], os.Args[7], os.Args[8], os.Args[9]
		st, err := store.Open(dataDir)
		must(err)
		defer st.Close()
		ah, err := auth.HashPassword(adminPass)
		must(err)
		a, err := st.CreateUser(adminUser, ah)
		must(err)
		must(st.AdminSetUserRole(a.ID, "admin"))
		uh, err := auth.HashPassword(user2Pass)
		must(err)
		u2, err := st.CreateUser(user2, uh)
		must(err)
		skID, err := st.CreateSkill(a.ID, skill, "旧库技能", "旧库迁移数据保留", "dev", "public")
		must(err)
		_, err = st.CreateVersion(&model.SkillVersion{
			SkillID: skID, Version: "1.0.0", Changelog: "legacy", SizeBytes: 42,
			PkgPath: "packages/legacy.zip", TreePath: "trees/legacy", CreatedBy: a.ID,
		}, "# legacy", nil)
		must(err)
		must(st.CreateSession(hashToken(sid), a.ID, 72*time.Hour))
		_, err = st.CreateToken(a.ID, "legacy-pat", hashToken(tok))
		must(err)
		out, _ := json.Marshal(map[string]any{"admin_id": a.ID, "user2_id": u2.ID, "skill_id": skID})
		fmt.Println(string(out))
	case "seed-user":
		// seed-user <dataDir> <username> <password>
		if len(os.Args) != 5 {
			must(fmt.Errorf("seed-user expects 3 args"))
		}
		st, err := store.Open(os.Args[2])
		must(err)
		defer st.Close()
		h, err := auth.HashPassword(os.Args[4])
		must(err)
		u, err := st.CreateUser(os.Args[3], h)
		must(err)
		out, _ := json.Marshal(map[string]any{"user_id": u.ID, "role": u.Role})
		fmt.Println(string(out))
	default:
		must(fmt.Errorf("unknown cmd %q", os.Args[1]))
	}
}
'''
    (seed_dir / "main.go").write_text(seed_main, encoding="utf-8")
    exe = tmp_root / ("gateseed.exe" if IS_WINDOWS else "gateseed")
    if env is None:
        env = _find_toolchain()
    env = go_tmp_env(env, tmp_root)
    res = run_cmd(["go", "build", "-o", str(exe), "./cmd/gateseed"], cwd=src, env=env, timeout=300)
    if res["rc"] != 0:
        raise RuntimeError(f"build gateseed failed rc={res['rc']}: {tail(res['out'], 1200)}")
    return exe


class DockerSite:
    def __init__(self, image, tmp_root, docker_env):
        self.image = image
        self.tmp = tmp_root
        self.env = docker_env
        self.containers = []
        self._seq = 0

    def cleanup(self):
        for name in list(self.containers):
            docker_cmd("rm", "-f", name, timeout=60)
        self.containers.clear()

    def start(self, hostdata, env_extra, name_hint="site", wait=True, timeout=45):
        self._seq += 1
        name = f"skillhub-gate-{name_hint}-{os.getpid()}-{self._seq}"
        port = free_port()
        args = ["run", "-d", "--name", name, "-p", f"127.0.0.1:{port}:8080",
                "-v", f"{Path(hostdata).resolve()}:/data"]
        base_env = {"PORT": "8080", "DATA_DIR": "/data", "GIN_MODE": "release", "TZ": "Asia/Shanghai"}
        base_env.update(env_extra)
        for k, v in base_env.items():
            args += ["-e", f"{k}={v}"]
        args.append(self.image)
        res = docker_cmd(*args, env=self.env, timeout=120)
        self.containers.append(name)
        info = {"name": name, "port": port, "base": f"http://127.0.0.1:{port}", "run_rc": res["rc"],
                "run_out": res["out"], "healthy": False}
        if res["rc"] != 0:
            return info
        if wait:
            info["healthy"] = wait_http(f"http://127.0.0.1:{port}/api/v1/healthz", timeout=timeout)
        return info

    def state(self, name):
        res = docker_cmd("inspect", "-f", "{{.State.Running}} {{.State.ExitCode}}", name, env=self.env, timeout=30)
        parts = res["out"].strip().split()
        if len(parts) < 2:
            return {"running": None, "exit_code": None, "raw": res["out"]}
        return {"running": parts[0] == "true", "exit_code": int(parts[1]) if parts[1].lstrip("-").isdigit() else None}

    def logs(self, name):
        return docker_cmd("logs", name, env=self.env, timeout=30)["out"]

    def exec_sh(self, name, script):
        return docker_cmd("exec", name, "sh", "-c", script, env=self.env, timeout=30)

    def restart(self, name):
        return docker_cmd("restart", "-t", "1", name, env=self.env, timeout=90)


def query_db(hostdata, sql, args=()):
    db = Path(hostdata) / "app.db"
    con = sqlite3.connect(str(db), timeout=10)
    try:
        cur = con.execute(sql, args)
        return cur.fetchall()
    finally:
        con.close()


def _bash_env(bash, base_env=None):
    """为 bash 子进程构造环境变量：把 bash 自带的 POSIX 工具目录前置到 PATH。

    Windows 下从 PowerShell 等精简 PATH 启动 Git Bash 时，非登录 shell 不加载
    /etc/profile，PATH 中缺少 Git\\usr\\bin 会导致脚本内的 awk/stat 等报
    command not found。这里仅相对 bash 可执行文件位置推导同级目录，不硬编码
    本机路径；并大小写不敏感地处理 Windows 的 Path/PATH，避免重复键。
    """
    env = dict(base_env if base_env is not None else os.environ)
    bdir = Path(bash).resolve().parent
    candidates = [
        bdir,
        bdir.parent / "bin",
        bdir.parent / "usr" / "bin",
        bdir.parent.parent / "bin",
        bdir.parent.parent / "usr" / "bin",
    ]
    extra = []
    seen = set()
    for cand in candidates:
        if not cand.is_dir():
            continue
        key = os.path.normcase(str(cand))
        if key in seen:
            continue
        seen.add(key)
        extra.append(str(cand))
    existing = ""
    path_key = None
    for k in env:
        if k.upper() == "PATH":
            path_key = k
            break
    if path_key is not None and isinstance(env.get(path_key), str):
        existing = env[path_key]
    parts = extra + ([existing] if existing else [])
    _env_set_ci(env, "PATH", os.pathsep.join(parts))
    return env


def _bash_probe(candidate):
    """探针校验候选可执行文件确实是可运行的 POSIX bash（排除 WSL stub 等）。"""
    try:
        proc = subprocess.run(
            [str(candidate), "-c", "echo ok"],
            env=_bash_env(candidate),
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=10,
        )
    except (OSError, subprocess.SubprocessError):
        return False
    return proc.returncode == 0 and "ok" in (proc.stdout or "")


def _find_bash():
    """定位可用的 POSIX bash，不硬编码任何本机绝对路径。

    Windows 默认 PATH 中 C:\\Windows\\System32 可能排在 Git 之前，导致
    shutil.which("bash") 命中 WSL stub（System32\\bash.exe）并在执行时报
    execvpe(/bin/bash) failed。因此 Windows 下优先从 git 安装目录逐级向上
    推导 Git Bash（usr/bin/bash.exe 或 bin/bash.exe），再遍历 PATH 中的
    bash 候选并跳过 System32/SysWOW64 的 WSL stub；所有候选均需通过一次
    `bash -c "echo ok"` 探针确认真正可执行。
    """
    candidates = []
    if IS_WINDOWS:
        git = shutil.which("git")
        if git:
            d = Path(git).resolve().parent
            for _ in range(8):
                for rel in (("usr", "bin", "bash.exe"), ("bin", "bash.exe")):
                    cand = d.joinpath(*rel)
                    if cand.is_file():
                        candidates.append(cand)
                if d.parent == d:
                    break
                d = d.parent
    else:
        w = shutil.which("bash")
        if w:
            candidates.append(Path(w))
    names = ("bash.exe", "bash") if IS_WINDOWS else ("bash",)
    for raw in (os.environ.get("PATH") or "").split(os.pathsep):
        raw = raw.strip().strip('"')
        if not raw:
            continue
        base = Path(raw)
        for name in names:
            cand = base / name
            if cand.is_file():
                candidates.append(cand)
    seen = set()
    for cand in candidates:
        key = os.path.normcase(str(cand))
        if key in seen:
            continue
        seen.add(key)
        if IS_WINDOWS:
            low = str(cand).replace("/", "\\").lower()
            if low.endswith("\\system32\\bash.exe") or low.endswith("\\syswow64\\bash.exe"):
                continue
        if _bash_probe(cand):
            return str(cand)
    return None


def release_script_checks():
    """对 deploy/cloud/skillhub-release 的 require_admin_env 做行为回归。

    以真实 bash 执行脚本中抽取的 require_admin_env 函数（stat 由同名 shell 函数注入，
    以规避宿主机文件系统权限位差异）；每次使用随机生成的临时口令，不写日志。
    空引号/重复键等回归用例必须由 require_admin_env 的业务拒绝（而非 bash 启动失败）满足。
    """
    script_path = REPO / "deploy" / "cloud" / "skillhub-release"
    results = []
    if not script_path.is_file():
        return [check("release_script_present", False, "deploy/cloud/skillhub-release missing")]
    text = script_path.read_text(encoding="utf-8")
    m = re.search(r"(?ms)^require_admin_env\(\)\s*\{.*?^\}", text)
    bash = _find_bash()
    if not m or not bash:
        return [check("release_script_extractable", False,
                      f"func_found={bool(m)} bash={bool(bash)}")]
    func = m.group(0)
    tmp = scratch_dir("skillhub-release-reg-")
    try:
        wrapper = tmp / "run_require.sh"
        wrapper.write_text("#!/usr/bin/env bash\nset -euo pipefail\n"
                           "stat() { echo \"${FAKE_MODE:-600}\"; }\n" + func + "\nrequire_admin_env\n",
                           encoding="utf-8")
        pw = rand_password("RelValid")

        def run_case(name, content, fake_mode="600", expect_reject=True, critical=True):
            case_dir = tmp / name
            case_dir.mkdir(parents=True, exist_ok=True)
            if content is not None:
                (case_dir / "admin.env").write_text(content, encoding="utf-8")
            env = _bash_env(bash)
            env["FAKE_MODE"] = fake_mode
            res = run_cmd([bash, str(wrapper)], cwd=case_dir, env=env, timeout=20)
            out = res["out"] or ""
            rejected = res["rc"] != 0
            if expect_reject:
                # 拒绝必须是 require_admin_env 的业务拒绝，不能是 bash 启动失败伪装：
                # 排除 WSL stub 的 execvpe(/bin/bash) 报错，并要求输出含脚本自身的拒绝提示。
                launch_error = "execvpe(/bin/bash)" in out
                business_reject = rejected and any(
                    key in out for key in ("admin.env", "BOOTSTRAP_ADMIN_PASSWORD", "600"))
                ok = rejected and not launch_error and business_reject
                detail = (f"rc={res['rc']} rejected={rejected} expect_reject={expect_reject} "
                          f"business_reject={business_reject} launch_error={launch_error}")
            else:
                ok = res["rc"] == 0
                detail = f"rc={res['rc']} rejected={rejected} expect_reject={expect_reject}"
            if not ok:
                detail += f" output={tail(out, 200)}"
            return check(name, ok, detail, critical=critical)

        results.append(run_case("release_valid_rejected_check", f"BOOTSTRAP_ADMIN_USERNAME=admin\nBOOTSTRAP_ADMIN_PASSWORD={pw}\n",
                                expect_reject=False))
        results.append(run_case("release_missing_file_rejected", None, expect_reject=True))
        results.append(run_case("release_empty_value_rejected", "BOOTSTRAP_ADMIN_PASSWORD=\n", expect_reject=True))
        results.append(run_case("release_blank_value_rejected", "BOOTSTRAP_ADMIN_PASSWORD=   \t\n", expect_reject=True))
        results.append(run_case("release_mode_open_rejected",
                                f"BOOTSTRAP_ADMIN_PASSWORD={pw}\n", fake_mode="644", expect_reject=True))
        results.append(run_case("release_quoted_value_accepted",
                                f"BOOTSTRAP_ADMIN_PASSWORD=\"{pw}#x\"\n", expect_reject=False))

        # 回归（已知缺陷 1）：空引号在 compose env_file 中解析为空串，脚本却视为非空放行
        q1 = run_case("release_empty_quotes_double_rejected", "BOOTSTRAP_ADMIN_PASSWORD=\"\"\n", expect_reject=True)
        q2 = run_case("release_empty_quotes_single_rejected", "BOOTSTRAP_ADMIN_PASSWORD=''\n", expect_reject=True)
        results.append(check("release_empty_quoted_password_rejected", q1["ok"] and q2["ok"],
                             f"double: {q1['detail']}; single: {q2['detail']}", critical=True))

        # 回归（已知缺陷 2）：重复键（compose 取最后一个；最后一个为空）应拒绝，脚本只看首行
        dup = run_case("release_duplicate_last_empty_rejected",
                       f"BOOTSTRAP_ADMIN_PASSWORD={pw}\nBOOTSTRAP_ADMIN_PASSWORD=\n", expect_reject=True)
        results.append(dup)
        # 重复键最后一个非空（compose 有效）应放行——脚本看首行空值会误拒
        results.append(run_case("release_duplicate_last_nonempty_accepted",
                                f"BOOTSTRAP_ADMIN_PASSWORD=\nBOOTSTRAP_ADMIN_PASSWORD={pw}\n",
                                expect_reject=False, critical=False))
    finally:
        rm_tree(tmp)
    return results


def deploy_d01(image, tmp_root, seeder, env, site, d01_checks):
    def add(name, ok, detail, critical=True):
        d01_checks.append(check(name, ok, detail, critical=critical))

    hostdata = tmp_root / "d01-data-v1"
    hostdata.mkdir(parents=True, exist_ok=True)
    legacy_admin = rand_user("legacy")
    legacy_admin_pw = rand_password("LegacyA")
    legacy_user = rand_user("olduser")
    legacy_user_pw = rand_password("LegacyU")
    new_admin = rand_user("newroot")
    new_admin_pw = rand_password("NewRoot")
    seeded_sid = "gate-sid-" + rand_hex(16)
    seeded_pat = "shu_gate_" + rand_hex(16)
    skill_name = "legacy-" + rand_hex(3)

    seed_res = run_cmd([str(seeder), "seed-legacy", str(hostdata), legacy_admin, legacy_admin_pw,
                        legacy_user, legacy_user_pw, skill_name, seeded_sid, seeded_pat], env=env, timeout=60)
    add("legacy_db_seeded", seed_res["rc"] == 0, f"rc={seed_res['rc']} out={tail(seed_res['out'], 300)}")

    site_info = site.start(hostdata, {"BOOTSTRAP_ADMIN_USERNAME": new_admin,
                                      "BOOTSTRAP_ADMIN_PASSWORD": new_admin_pw},
                           name_hint="d01", wait=False)
    base = site_info["base"]
    api = Api(base)
    healthy = site_info["healthy"] if site_info["run_rc"] == 0 else False
    if site_info["run_rc"] == 0 and not healthy:
        healthy = wait_http(base + "/api/v1/healthz", timeout=45)
    add("container_started_healthy", healthy,
        f"run_rc={site_info['run_rc']} healthy={healthy} logs={tail(site.logs(site_info['name']), 500)}")

    if healthy:
        st, hdrs, body, _ = api.json("GET", "/api/v1/healthz")
        add("healthz_ok", st == 200 and body == {"status": "ok"}, f"status={st} body={body}")

        # 新管理员：登录 + 管理接口可用
        st, body, sid_new = api.login(new_admin, new_admin_pw)
        add("new_admin_login_role_admin", st == 200 and body and body.get("role") == "admin" and sid_new,
            f"status={st} role={body.get('role') if body else None}")
        st_stats, _, stats, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_new))
        add("new_admin_can_access_admin_api", st_stats == 200 and stats and stats.get("admins") == 1,
            f"status={st_stats} stats={stats}")

        # 旧管理员：被降级但仍可登录，管理接口 403
        st, body, sid_legacy = api.login(legacy_admin, legacy_admin_pw)
        add("legacy_admin_login_demoted_to_user", st == 200 and body and body.get("role") == "user",
            f"status={st} role={body.get('role') if body else None}")
        st, _, _, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_legacy))
        add("legacy_admin_admin_api_403", st == 403, f"status={st}")
        # 旧管理员数据保留：技能仍可读且归属不变
        st_sk, _, sk_body, _ = api.json("GET", f"/api/v1/skills/{legacy_admin}/{skill_name}")
        add("legacy_data_preserved", st_sk == 200 and sk_body and sk_body.get("owner") == legacy_admin,
            f"status={st_sk} owner={sk_body.get('owner') if sk_body else None}")

        # 普通旧用户不受影响
        st, body, _ = api.login(legacy_user, legacy_user_pw)
        add("ordinary_user_login_role_user", st == 200 and body and body.get("role") == "user",
            f"status={st} role={body.get('role') if body else None}")

        # 旧会话与 PAT 失效
        st, _, _, _ = api.json("GET", "/api/v1/my/skills", headers=cookie_hdr(seeded_sid))
        add("legacy_session_revoked", st == 401, f"status={st}")
        st, _, _, _ = api.json("GET", "/api/v1/my/skills", headers=bearer_hdr(seeded_pat))
        add("legacy_pat_revoked", st == 401, f"status={st}")

        # 时区实测（镜像/环境 TZ=Asia/Shanghai，+0800）
        tz_name = site.exec_sh(site_info["name"], "echo $TZ").get("out", "").strip()
        tz_off = site.exec_sh(site_info["name"], "date +%z").get("out", "").strip()
        add("container_timezone_applied", tz_name == "Asia/Shanghai" and tz_off == "+0800",
            f"TZ={tz_name} offset={tz_off}")

        # 重启持久化与幂等：docker restart 同一卷，不重复创建、不重新提权、数据仍在
        rs = site.restart(site_info["name"])
        healthy2 = rs["rc"] == 0 and wait_http(base + "/api/v1/healthz", timeout=45)
        add("restart_healthy", healthy2, f"restart_rc={rs['rc']} healthy={healthy2}")
        if healthy2:
            st, body, sid_new2 = api.login(new_admin, new_admin_pw)
            add("restart_new_admin_persisted", st == 200 and body and body.get("role") == "admin",
                f"status={st} role={body.get('role') if body else None}")
            st_stats, _, stats2, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_new2))
            add("restart_single_admin_idempotent", st_stats == 200 and stats2 and stats2.get("admins") == 1,
                f"status={st_stats} stats={stats2}")
            st, body, _ = api.login(legacy_admin, legacy_admin_pw)
            add("restart_legacy_still_user", st == 200 and body and body.get("role") == "user",
                f"status={st} role={body.get('role') if body else None}")
            st_sk, _, sk_body, _ = api.json("GET", f"/api/v1/skills/{legacy_admin}/{skill_name}")
            add("restart_data_still_present", st_sk == 200 and sk_body and sk_body.get("owner") == legacy_admin,
                f"status={st_sk}")
            st, _, _, _ = api.json("GET", "/api/v1/my/skills", headers=cookie_hdr(seeded_sid))
            add("restart_revocation_persisted", st == 401, f"status={st}")
            logs = site.logs(site_info["name"])
            add("restart_idempotent_log_unchanged", "action=unchanged" in logs,
                f"logs_tail={tail(logs, 400)}")

        # 配置错误：旧库同名普通用户占用管理员名 → 启动安全拒绝（非零退出、有指引、不接管）
        conflict_data = tmp_root / "d01-conflict"
        conflict_data.mkdir(parents=True, exist_ok=True)
        conflict_user = "admin"
        conflict_pw = rand_password("OrdAdmin")
        sres = run_cmd([str(seeder), "seed-user", str(conflict_data), conflict_user, conflict_pw], env=env, timeout=60)
        add("conflict_db_seeded", sres["rc"] == 0, f"rc={sres['rc']} {tail(sres['out'], 200)}")
        c_info = site.start(conflict_data, {"BOOTSTRAP_ADMIN_USERNAME": conflict_user,
                                            "BOOTSTRAP_ADMIN_PASSWORD": rand_password("Take")},
                            name_hint="d01conflict", wait=False)
        exited = False
        state = {}
        deadline = time.time() + 20
        while time.time() < deadline:
            state = site.state(c_info["name"])
            if state.get("running") is False:
                exited = True
                break
            time.sleep(0.5)
        logs_c = site.logs(c_info["name"])
        add("conflict_startup_refused", exited and state.get("exit_code") not in (0, None),
            f"exited={exited} state={state} logs_tail={tail(logs_c, 400)}")
        add("conflict_log_guidance_no_takeover",
            ("已被普通用户占用" in logs_c) and ("不会自动接管" in logs_c),
            f"logs_tail={tail(logs_c, 500)}")
        # 失败恢复：换管理员名可正常启动；原普通用户未被接管且口令不变
        rec_pw = rand_password("Recover")
        rec_user = rand_user("recroot")
        rec_info = site.start(conflict_data, {"BOOTSTRAP_ADMIN_USERNAME": rec_user,
                                              "BOOTSTRAP_ADMIN_PASSWORD": rec_pw},
                              name_hint="d01recover", wait=True, timeout=45)
        add("conflict_recovery_started", rec_info["healthy"], f"healthy={rec_info['healthy']}")
        if rec_info["healthy"]:
            rec_api = Api(rec_info["base"])
            st, body, sid_ord = rec_api.login(conflict_user, conflict_pw)
            add("conflict_ordinary_user_not_taken_over", st == 200 and body and body.get("role") == "user",
                f"status={st} role={body.get('role') if body else None}")
            st_ord_admin, _, _, _ = rec_api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_ord))
            add("conflict_ordinary_user_admin_403", st_ord_admin == 403, f"status={st_ord_admin}")
            st_rec, body_rec, _ = rec_api.login(rec_user, rec_pw)
            add("conflict_recovery_new_admin",
                st_rec == 200 and body_rec and body_rec.get("role") == "admin",
                f"status={st_rec} role={body_rec.get('role') if body_rec else None}")
            docker_cmd("stop", "-t", "1", rec_info["name"], env=env, timeout=60)
            rows = query_db(conflict_data, "SELECT username, role FROM users ORDER BY id")
            add("conflict_db_no_takeover",
                sorted(rows) == sorted([(conflict_user, "user"), (rec_user, "admin")]),
                f"rows={rows}")

        # 云端 compose 强制 admin.env：缺失时 compose 配置即失败
        compose_dir = tmp_root / "compose-check"
        compose_dir.mkdir(parents=True, exist_ok=True)
        shutil.copy2(REPO / "deploy" / "cloud" / "compose.yaml", compose_dir / "compose.yaml")
        compose_env = dict(env)
        compose_env["VERSION"] = "0" * 40
        c_missing = docker_cmd("compose", "-f", str(compose_dir / "compose.yaml"), "config",
                               env=compose_env, timeout=60)
        add("cloud_compose_requires_admin_env",
            c_missing["rc"] != 0 and ("admin.env" in c_missing["out"] or "env file" in c_missing["out"]),
            f"rc={c_missing['rc']} out={tail(c_missing['out'], 400)}")
        (compose_dir / "admin.env").write_text(
            f"BOOTSTRAP_ADMIN_USERNAME=admin\nBOOTSTRAP_ADMIN_PASSWORD={rand_password('Cmp')}\n",
            encoding="utf-8")
        c_ok = docker_cmd("compose", "-f", str(compose_dir / "compose.yaml"), "config",
                          env=compose_env, timeout=60)
        add("cloud_compose_valid_with_admin_env", c_ok["rc"] == 0,
            f"rc={c_ok['rc']} out={tail(c_ok['out'], 300)}")


def deploy_d02(image, tmp_root, seeder, env, site, d02_checks):
    def add(name, ok, detail, critical=True):
        d02_checks.append(check(name, ok, detail, critical=critical))

    # 1) 空配置防提权：未配置/空口令启动照常，但注册只产生 user、库中无管理员
    empty_data = tmp_root / "d02-empty"
    empty_data.mkdir(parents=True, exist_ok=True)
    e_info = site.start(empty_data, {"BOOTSTRAP_ADMIN_PASSWORD": ""}, name_hint="d02empty", wait=True, timeout=45)
    add("empty_config_starts", e_info["healthy"], f"healthy={e_info['healthy']}")
    if e_info["healthy"]:
        api = Api(e_info["base"])
        u1 = rand_user("empty")
        st, body, sid = api.register(u1, rand_password("Empty"))
        add("empty_config_register_role_user",
            st == 200 and body and body.get("role") == "user",
            f"status={st} role={body.get('role') if body else None}")
        st, _, _, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid))
        add("empty_config_registered_user_admin_403", st == 403, f"status={st}")
        # 未配置时同名 admin 注册也只是普通用户
        st2, body2, sid2 = api.register("admin", rand_password("EmptyAdm"))
        add("empty_config_admin_name_register_is_user",
            st2 == 200 and body2 and body2.get("role") == "user",
            f"status={st2} role={body2.get('role') if body2 else None}")
        st3, _, _, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid2))
        add("empty_config_admin_name_no_privilege", st3 == 403, f"status={st3}")
        docker_cmd("stop", "-t", "1", e_info["name"], env=env, timeout=60)
        rows = query_db(empty_data, "SELECT role, COUNT(*) FROM users GROUP BY role")
        admins = dict(rows).get("admin", 0)
        add("empty_config_db_zero_admins", admins == 0, f"role_counts={rows}")

    # 2) 凭据轮换失效旧会话/PAT + 重启持久化
    rot_data = tmp_root / "d02-rotate"
    rot_data.mkdir(parents=True, exist_ok=True)
    admin_u = rand_user("rotroot")
    pw1 = rand_password("Rot1")
    pw2 = rand_password("Rot2")
    keep_u = rand_user("keep")
    keep_pw = rand_password("Keep")
    r1 = site.start(rot_data, {"BOOTSTRAP_ADMIN_USERNAME": admin_u, "BOOTSTRAP_ADMIN_PASSWORD": pw1},
                    name_hint="d02rot1", wait=True, timeout=45)
    add("rotation_initial_start", r1["healthy"], f"healthy={r1['healthy']}")
    old_sid = None
    old_pat = None
    if r1["healthy"]:
        api = Api(r1["base"])
        st, body, old_sid = api.login(admin_u, pw1)
        st_tok, _, tok_body, _ = api.json("POST", "/api/v1/tokens", {"name": "rot-pat"}, headers=cookie_hdr(old_sid))
        old_pat = tok_body.get("token") if tok_body else None
        add("rotation_initial_credentials_work",
            st == 200 and st_tok == 200 and bool(old_pat), f"login={st} token={st_tok}")
        st_k, body_k, _ = api.register(keep_u, keep_pw)
        add("rotation_keep_user_registered", st_k == 200 and body_k and body_k.get("role") == "user",
            f"status={st_k}")
        docker_cmd("stop", "-t", "1", r1["name"], env=env, timeout=60)

    r2 = site.start(rot_data, {"BOOTSTRAP_ADMIN_USERNAME": admin_u, "BOOTSTRAP_ADMIN_PASSWORD": pw2},
                    name_hint="d02rot2", wait=True, timeout=45)
    add("rotation_restart_with_new_password", r2["healthy"], f"healthy={r2['healthy']}")
    if r2["healthy"]:
        api2 = Api(r2["base"])
        if old_sid:
            st, _, _, _ = api2.json("GET", "/api/v1/my/skills", headers=cookie_hdr(old_sid))
            add("rotation_old_session_invalid", st == 401, f"status={st}")
        if old_pat:
            st, _, _, _ = api2.json("GET", "/api/v1/my/skills", headers=bearer_hdr(old_pat))
            add("rotation_old_pat_invalid", st == 401, f"status={st}")
        st_old, _, _ = api2.login(admin_u, pw1)
        add("rotation_old_password_rejected", st_old == 401, f"status={st_old}")
        st_new, body_new, sid_new = api2.login(admin_u, pw2)
        add("rotation_new_password_login_admin",
            st_new == 200 and body_new and body_new.get("role") == "admin" and bool(sid_new),
            f"status={st_new} role={body_new.get('role') if body_new else None}")
        st_stats, _, stats, _ = api2.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_new))
        add("rotation_single_admin", st_stats == 200 and stats and stats.get("admins") == 1,
            f"status={st_stats} stats={stats}")
        st_keep, body_keep, _ = api2.login(keep_u, keep_pw)
        add("rotation_other_data_persists", st_keep == 200 and body_keep and body_keep.get("role") == "user",
            f"status={st_keep}")
        docker_cmd("stop", "-t", "1", r2["name"], env=env, timeout=60)

    # 3) 并发一致性：并发注册只产生 user，配置管理员名不可被抢占，库内仅 1 个管理员
    conc_data = tmp_root / "d02-concurrent"
    conc_data.mkdir(parents=True, exist_ok=True)
    c_admin = rand_user("concroot")
    c_pw = rand_password("ConcAdm")
    c_info = site.start(conc_data, {"BOOTSTRAP_ADMIN_USERNAME": c_admin, "BOOTSTRAP_ADMIN_PASSWORD": c_pw},
                        name_hint="d02conc", wait=True, timeout=45)
    add("concurrent_instance_started", c_info["healthy"], f"healthy={c_info['healthy']}")
    if c_info["healthy"]:
        api = Api(c_info["base"])
        pw = rand_password("ConcUser")
        names = [rand_user("cu") for _ in range(6)]

        def reg(name):
            st, body, sid = api.register(name, pw)
            return name, st, body, sid

        with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
            results = list(pool.map(reg, names))
        ok_reg = all(st == 200 and body and body.get("role") == "user" and sid for _, st, body, sid in results)
        add("concurrent_distinct_registrations_user", ok_reg,
            f"statuses={[(n, st) for n, st, _, _ in results]}")
        # 每个会话确认身份为 user
        me_ok = True
        for _, _, _, sid in results:
            st, _, body, _ = api.json("GET", "/api/v1/auth/me", headers=cookie_hdr(sid))
            if st != 200 or not body or body.get("role") != "user":
                me_ok = False
        add("concurrent_sessions_role_user", me_ok, f"all_user={me_ok}")
        time.sleep(4)  # 令牌桶回补（限流 10 burst / 30min refill）
        # 并发抢注配置管理员用户名 → 全部 409（不占用/不覆盖）
        def squat(_):
            st, body, _ = api.register(c_admin, rand_password("Squat"))
            return st, body

        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
            sq = list(pool.map(squat, range(3)))
        add("concurrent_admin_username_squat_409", all(st == 409 for st, _ in sq),
            f"statuses={[st for st, _ in sq]}")
        st_admin, body_admin, _ = api.login(c_admin, c_pw)
        add("concurrent_bootstrap_admin_intact",
            st_admin == 200 and body_admin and body_admin.get("role") == "admin",
            f"status={st_admin} role={body_admin.get('role') if body_admin else None}")
        docker_cmd("stop", "-t", "1", c_info["name"], env=env, timeout=60)
        rows = query_db(conc_data, "SELECT username, role FROM users")
        by_role = {}
        for _, role in rows:
            by_role[role] = by_role.get(role, 0) + 1
        admin_rows = [u for u, r in rows if r == "admin"]
        add("concurrent_db_consistent",
            by_role.get("admin") == 1 and by_role.get("user") == 6 and admin_rows == [c_admin],
            f"role_counts={by_role} admin_rows={admin_rows}")

    # 4) 失败恢复：同名冲突拒绝启动后换名恢复、原普通用户与数据不受损
    fr_data = tmp_root / "d02-failure"
    fr_data.mkdir(parents=True, exist_ok=True)
    ordinary = "admin"
    ordinary_pw = rand_password("Ord")
    sres = run_cmd([str(seeder), "seed-user", str(fr_data), ordinary, ordinary_pw], env=env, timeout=60)
    add("failure_db_seeded", sres["rc"] == 0, f"rc={sres['rc']} {tail(sres['out'], 200)}")
    bad = site.start(fr_data, {"BOOTSTRAP_ADMIN_USERNAME": ordinary,
                               "BOOTSTRAP_ADMIN_PASSWORD": rand_password("Bad")},
                     name_hint="d02fail", wait=False)
    exited = False
    state = {}
    deadline = time.time() + 20
    while time.time() < deadline:
        state = site.state(bad["name"])
        if state.get("running") is False:
            exited = True
            break
        time.sleep(0.5)
    bad_logs = site.logs(bad["name"])
    add("failure_conflict_exits_nonzero", exited and state.get("exit_code") not in (0, None),
        f"exited={exited} state={state} logs={tail(bad_logs, 300)}")
    rec_admin = rand_user("frec")
    rec_pw = rand_password("FRecPw")
    good = site.start(fr_data, {"BOOTSTRAP_ADMIN_USERNAME": rec_admin, "BOOTSTRAP_ADMIN_PASSWORD": rec_pw},
                      name_hint="d02rec", wait=True, timeout=45)
    add("failure_recovery_starts", good["healthy"], f"healthy={good['healthy']}")
    if good["healthy"]:
        api = Api(good["base"])
        st_ord, body_ord, _ = api.login(ordinary, ordinary_pw)
        add("failure_recovery_ordinary_intact",
            st_ord == 200 and body_ord and body_ord.get("role") == "user",
            f"status={st_ord} role={body_ord.get('role') if body_ord else None}")
        st_rec, body_rec, sid_rec = api.login(rec_admin, rec_pw)
        add("failure_recovery_new_admin_works",
            st_rec == 200 and body_rec and body_rec.get("role") == "admin",
            f"status={st_rec} role={body_rec.get('role') if body_rec else None}")
        st_s, _, stats, _ = api.json("GET", "/api/v1/admin/stats", headers=cookie_hdr(sid_rec))
        add("failure_recovery_single_admin", st_s == 200 and stats and stats.get("admins") == 1,
            f"status={st_s} stats={stats}")
        docker_cmd("stop", "-t", "1", good["name"], env=env, timeout=60)

    # 5) 发布脚本 require_admin_env 回归（空引号 / 重复键空口令缺陷记录为失败）
    d02_checks.extend(release_script_checks())


def cmd_deploy():
    env = _find_toolchain()
    tmp_root = scratch_dir("skillhub-gate-deploy-")
    env = go_tmp_env(env, tmp_root)
    d01_checks, d02_checks = [], []
    deploy_meta = {}
    site = None
    image = None
    try:
        dv = docker_cmd("version", "--format", "{{.Server.Version}}", env=env, timeout=30)
        deploy_meta["docker_server_version"] = dv["out"].strip()
        deploy_meta["gotmpdir_configured"] = bool(env.get("GOTMPDIR")) and Path(env["GOTMPDIR"]).is_dir()
        d01_checks.append(check("docker_available", dv["rc"] == 0, f"rc={dv['rc']} {tail(dv['out'], 200)}"))
        if dv["rc"] == 0:
            seeder = build_seeder(tmp_root, env)
            image = f"skillhub-gate-app:{secrets.token_hex(4)}"
            log("building isolated image from current tree ...")
            build = run_cmd(["docker", "build", "-f", "deploy/Dockerfile", "-t", image, "."],
                            cwd=REPO, env=env, timeout=900)
            deploy_meta["image"] = image
            deploy_meta["image_build"] = {"exit_code": build["rc"], "duration_s": build["duration_s"],
                                          "output_tail": tail(build["out"], 600)}
            d01_checks.append(check("docker_image_built", build["rc"] == 0,
                                    f"rc={build['rc']} out={tail(build['out'], 500)}"))
            if build["rc"] == 0:
                site = DockerSite(image, tmp_root, env)
                try:
                    deploy_d01(image, tmp_root, seeder, env, site, d01_checks)
                except Exception as exc:  # noqa: BLE001
                    d01_checks.append(check("d01_runner_completed", False, f"exception: {exc}"))
                try:
                    deploy_d02(image, tmp_root, seeder, env, site, d02_checks)
                except Exception as exc:  # noqa: BLE001
                    d02_checks.append(check("d02_runner_completed", False, f"exception: {exc}"))
                finally:
                    site.cleanup()
            else:
                d02_checks.append(check("docker_image_available", False, "image build failed"))
    except Exception as exc:  # noqa: BLE001
        d01_checks.append(check("deploy_runner_completed", False, f"exception: {exc}"))
        if not d02_checks:
            d02_checks.append(check("deploy_runner_completed", False, f"exception: {exc}"))
    finally:
        if site is not None:
            try:
                site.cleanup()
            except Exception:  # noqa: BLE001
                pass
        if image:
            try:
                docker_cmd("rmi", "-f", image, env=env, timeout=120)
            except Exception:  # noqa: BLE001
                pass
        rm_tree(tmp_root)

    case_d01 = make_case("D01", d01_checks, "隔离 Docker 旧库升级/权限/重启/时区/配置错误均实测通过")
    case_d02 = make_case("D02", d02_checks, "空配置防提权/凭据撤销/并发/失败恢复均实测通过")
    all_checks = d01_checks + d02_checks
    critical = sum(1 for c in all_checks if not c.get("ok") and c.get("critical"))
    case_d01["evidence"].update(deploy_meta)
    case_d02["evidence"].update(deploy_meta)
    case_d01["evidence"].update({"critical_failures": sum(1 for c in d01_checks if not c.get("ok") and c.get("critical"))})
    case_d02["evidence"].update({"critical_failures": sum(1 for c in d02_checks if not c.get("ok") and c.get("critical"))})
    log(f"D01: {case_d01['status']} - {case_d01['detail']}")
    log(f"D02: {case_d02['status']} - {case_d02['detail']}")
    log(f"deploy critical failures: {critical}")
    write_report([case_d01, case_d02], {"critical": critical}, extra_top={"critical": critical})
    return 0 if all(c["status"] == "pass" for c in (case_d01, case_d02)) else 1


# ------------------------------------------------------------------ metrics


def make_skill_zip(owner_skill, version="1.0.0", marker="gate"):
    buf = __import__("io").BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("SKILL.md",
                    f"---\nname: {owner_skill}\ndescription: gate load test skill\n---\n\n# {owner_skill}\n\n{marker}\n")
    return buf.getvalue()


def multipart_publish(api, sid, skill_name, zip_bytes, version="1.0.0"):
    boundary = "----skillhubgate" + rand_hex(8)
    parts = []

    def add_field(name, value):
        parts.append((f"--{boundary}\r\nContent-Disposition: form-data; name=\"{name}\"\r\n\r\n{value}\r\n").encode())

    add_field("name", skill_name)
    add_field("version", version)
    add_field("visibility", "public")
    add_field("category", "dev")
    add_field("description", "gate metrics load fixture")
    parts.append((f"--{boundary}\r\nContent-Disposition: form-data; name=\"package\"; filename=\"{skill_name}.zip\"\r\n"
                  f"Content-Type: application/zip\r\n\r\n").encode() + zip_bytes + b"\r\n")
    parts.append(f"--{boundary}--\r\n".encode())
    body = b"".join(parts)
    headers = {"Content-Type": f"multipart/form-data; boundary={boundary}", **cookie_hdr(sid)}
    return api.request("POST", "/api/v1/skills", raw=body, headers=headers, timeout=60, ctype=None)


def proc_rss_mb(pid):
    try:
        if IS_WINDOWS:
            res = subprocess.run(["tasklist", "/FI", f"PID eq {pid}", "/FO", "CSV", "/NH"],
                                 capture_output=True, text=True, timeout=10)
            m = re.search(r'"([\d,]+)\s*K"', res.stdout)
            if m:
                return round(int(m.group(1).replace(",", "")) / 1024.0, 2)
            return None
        out = Path(f"/proc/{pid}/status").read_text(encoding="utf-8")
        m = re.search(r"VmRSS:\s+(\d+)\s+kB", out)
        return round(int(m.group(1)) / 1024.0, 2) if m else None
    except Exception:  # noqa: BLE001
        return None


def metric_m01(env, tmp_root):
    """局部隔离低压持续接口实测：记录请求数、耗时、错误率、p95 与进程 RSS。"""
    binary = tmp_root / ("skillhub-m01.exe" if IS_WINDOWS else "skillhub-m01")
    build = run_cmd(["go", "build", "-trimpath", "-o", str(binary), "."],
                    cwd=REPO / "server", env=env, timeout=300)
    if build["rc"] != 0:
        return None, {"error": f"go build failed rc={build['rc']}: {tail(build['out'], 800)}"}
    data_dir = tmp_root / "m01-data"
    data_dir.mkdir(parents=True, exist_ok=True)
    port = free_port()
    admin_u = rand_user("m01adm")
    admin_pw = rand_password("M01Adm")
    run_env = dict(env)
    run_env.update({
        "PORT": str(port), "DATA_DIR": str(data_dir), "GIN_MODE": "release", "TZ": "Asia/Shanghai",
        "BOOTSTRAP_ADMIN_USERNAME": admin_u, "BOOTSTRAP_ADMIN_PASSWORD": admin_pw,
    })
    log_file = open(tmp_root / "m01-server.log", "w", encoding="utf-8")
    proc = subprocess.Popen([str(binary)], env=run_env, stdout=log_file, stderr=subprocess.STDOUT)
    try:
        base = f"http://127.0.0.1:{port}"
        if not wait_http(base + "/api/v1/healthz", timeout=30):
            return None, {"error": "server not healthy", "log": tail((tmp_root / "m01-server.log").read_text(errors="replace"), 800)}
        api = Api(base)
        # 造少量真实数据（普通注册用户 + 公有技能）
        owner = rand_user("m01owner")
        owner_pw = rand_password("M01Own")
        st_reg, body_reg, sid = api.register(owner, owner_pw)
        if st_reg != 200 or not sid:
            return None, {"error": f"register owner failed status={st_reg} body={body_reg}"}
        skill_names = []
        for i in range(3):
            name = f"m01-skill-{i}-{rand_hex(2)}"
            zip_bytes = make_skill_zip(name)
            st_pub, _, raw_pub = multipart_publish(api, sid, name, zip_bytes)
            if st_pub != 200:
                return None, {"error": f"publish {name} failed status={st_pub} body={raw_pub[:300]!r}"}
            skill_names.append(name)
        endpoints = [
            "/api/v1/healthz",
            "/api/v1/skills?page=1&size=10",
            f"/api/v1/skills?query={skill_names[0]}",
            f"/api/v1/skills/{owner}/{skill_names[0]}",
            "/api/v1/tags",
            "/api/v1/rankings?metric=downloads&period=7d&limit=10",
        ]
        for ep in endpoints:
            st, _, _ = api.request("GET", ep)
            if st != 200:
                return None, {"error": f"endpoint warmup {ep} status={st}"}

        duration = 15.0
        workers = 4
        pace = 0.08  # 每 worker 间隔 → 合计约 40 req/s 低压
        latencies = []
        errors = 0
        lock = threading.Lock()
        max_rss = [proc_rss_mb(proc.pid)]
        stop = threading.Event()

        def sampler():
            while not stop.is_set():
                rss = proc_rss_mb(proc.pid)
                if rss is not None:
                    with lock:
                        if max_rss[0] is None or rss > max_rss[0]:
                            max_rss[0] = rss
                time.sleep(0.5)

        def worker(wid):
            nonlocal errors
            idx = wid
            end = time.time() + duration
            while time.time() < end:
                ep = endpoints[idx % len(endpoints)]
                idx += 1
                t0 = time.perf_counter()
                st, _, _ = api.request("GET", ep, timeout=10)
                dt = (time.perf_counter() - t0) * 1000.0
                with lock:
                    latencies.append(dt)
                    if st != 200:
                        errors += 1
                time.sleep(pace)

        sampler_thread = threading.Thread(target=sampler, daemon=True)
        sampler_thread.start()
        t_start = time.time()
        threads = [threading.Thread(target=worker, args=(i,)) for i in range(workers)]
        for t in threads:
            t.start()
        for t in threads:
            t.join()
        elapsed = time.time() - t_start
        stop.set()
        sampler_thread.join(timeout=2)

        total = len(latencies)
        if total == 0:
            return None, {"error": "no requests completed"}
        ordered = sorted(latencies)
        p95 = ordered[max(0, math.ceil(0.95 * total) - 1)]
        p50 = ordered[max(0, math.ceil(0.50 * total) - 1)]
        error_rate = errors / total
        result = {
            "requests": total,
            "errors": errors,
            "elapsed_s": round(elapsed, 2),
            "rps": round(total / elapsed, 2) if elapsed > 0 else None,
            "errorRate": round(error_rate, 6),
            "p50_ms": round(p50, 3),
            "p95": round(p95, 3),
            "max_latency_ms": round(ordered[-1], 3),
            "rss_mb": max_rss[0],
            "workers": workers,
            "endpoints": endpoints,
            "duration_target_s": duration,
        }
        return result, {"build": {"exit_code": build["rc"]}, "server_log_tail": tail((tmp_root / "m01-server.log").read_text(errors="replace"), 500)}
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
        log_file.close()


def go_func_ranges(path):
    """简单解析 Go 文件函数行范围：返回 [(name, start_line, end_line)]（1-based，含）。"""
    text = path.read_text(encoding="utf-8")
    lines = text.splitlines()
    funcs = []
    i = 0
    while i < len(lines):
        m = re.match(r"^func\s+(?:\([^)]*\)\s*)?(\w+)\s*\(", lines[i])
        if m:
            name = m.group(1)
            depth = 0
            started = False
            end = i
            j = i
            while j < len(lines):
                for ch in lines[j]:
                    if ch == "{":
                        depth += 1
                        started = True
                    elif ch == "}":
                        depth -= 1
                if started and depth == 0:
                    end = j
                    break
                j += 1
            funcs.append((name, i + 1, end + 1))
            i = end + 1
        else:
            i += 1
    return funcs


def metric_m02(env, tmp_root):
    """改动管理逻辑 Go 语句覆盖率（coverprofile 实测聚合）。"""
    prof = tmp_root / "cover.out"
    cmd = ["go", "test", "./internal/store", "./internal/api", "-count=1",
           "-coverpkg=./internal/store,./internal/api", f"-coverprofile={prof}"]
    res = run_cmd(cmd, cwd=REPO / "server", env=env, timeout=GO_TEST_TIMEOUT)
    if res["rc"] != 0 or not prof.is_file():
        return None, {"error": f"coverage run failed rc={res['rc']}", "output_tail": tail(res["out"], 1200)}
    # 解析 profile 并按目标范围聚合（改动管理逻辑：bootstrap_admin.go 全文件 +
    # users.go 的 CreateUser 函数；即本次管理员收敛/注册逻辑的关键实现）。
    targets = []  # (file_suffix, start_line, end_line, block_key_extra)
    store_dir = REPO / "server" / "internal" / "store"
    ba = store_dir / "bootstrap_admin.go"
    targets.append(("skillhub/internal/store/bootstrap_admin.go", 1, 10 ** 9))
    users = store_dir / "users.go"
    create_range = [r for r in go_func_ranges(users) if r[0] == "CreateUser"]
    if create_range:
        _, s_line, e_line = create_range[0]
        targets.append(("skillhub/internal/store/users.go", s_line, e_line))
    blocks = {}
    for line in prof.read_text(encoding="utf-8").splitlines():
        if not line or line.startswith("mode:"):
            continue
        m = re.match(r"^(.+):(\d+)\.\d+,(\d+)\.\d+\s+(\d+)\s+(\d+)$", line)
        if not m:
            continue
        file_name, in_start, in_end, stmts, count = m.group(1), int(m.group(2)), int(m.group(3)), int(m.group(4)), int(m.group(5))
        for suffix, s, e in targets:
            if file_name.endswith(suffix) and s <= in_start <= e:
                key = (file_name, in_start, in_end, stmts)
                blocks[key] = max(blocks.get(key, 0), count)
                break
    total_stmts = sum(k[3] for k in blocks)
    covered_stmts = sum(k[3] for k, c in blocks.items() if c > 0)
    pct = round(100.0 * covered_stmts / total_stmts, 2) if total_stmts else 0.0
    return pct, {
        "command": "go test ./internal/store ./internal/api -count=1 -coverpkg=./internal/store,./internal/api -coverprofile=...",
        "exit_code": res["rc"],
        "duration_s": res["duration_s"],
        "scope": ["internal/store/bootstrap_admin.go (all funcs)", "internal/store/users.go:CreateUser"],
        "statements_total": total_stmts,
        "statements_covered": covered_stmts,
        "coverage": pct,
        "raw_pct_unweighted_blocks": round(100.0 * sum(1 for c in blocks.values() if c > 0) / len(blocks), 2) if blocks else 0.0,
        "output_tail": tail(res["out"], 500),
    }


MUTANTS = [
    {"id": "MUT01", "file": "internal/store/bootstrap_admin.go",
     "old": 'if strings.TrimSpace(rawPassword) == "" {',
     "new": "if false {",
     "desc": "空口令跳过判定失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT02", "file": "internal/store/bootstrap_admin.go",
     "old": 'username, hash, "admin", nowStr())',
     "new": 'username, hash, "user", nowStr())',
     "desc": "启动同步创建用户角色降为 user",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT03", "file": "internal/store/bootstrap_admin.go",
     "old": 'case existingRole != "admin":',
     "new": "case false:",
     "desc": "同名普通用户冲突拒绝分支失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT04", "file": "internal/store/bootstrap_admin.go",
     "old": "if !passOK || existingDisabled != 0 {",
     "new": "if !passOK {",
     "desc": "禁用管理员恢复启用判定失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT05", "file": "internal/store/bootstrap_admin.go",
     "old": "if rerr := revokeCredentials(tx, designatedID); rerr != nil {",
     "new": "if rerr := error(nil); rerr != nil {",
     "desc": "指定管理员凭据变化不撤销旧会话/PAT",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT06", "file": "internal/store/bootstrap_admin.go",
     "old": "UPDATE users SET role='user' WHERE id=? AND role='admin'",
     "new": "UPDATE users SET role='user' WHERE id=? AND role='user'",
     "desc": "其他管理员降级语句失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT07", "file": "internal/store/bootstrap_admin.go",
     "old": "WHERE role='admin' AND id<>?",
     "new": "WHERE role='admin' AND id=?",
     "desc": "列出其他管理员条件取反（误降级指定管理员）",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT08", "file": "internal/store/bootstrap_admin.go",
     "old": "UPDATE tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL",
     "new": "UPDATE tokens SET revoked_at=? WHERE user_id=? AND 1=0",
     "desc": "撤销 PAT 语句失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT09", "file": "internal/store/bootstrap_admin.go",
     "old": "DELETE FROM sessions WHERE user_id=?",
     "new": "DELETE FROM sessions WHERE user_id=? AND 1=0",
     "desc": "清理会话语句失效",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT10", "file": "internal/store/bootstrap_admin.go",
     "old": 'if action == "unchanged" {',
     "new": "if false {",
     "desc": "降级旧管理员时动作未标记 synced",
     "tests": r"^(TestEnsureBootstrapAdmin|TestCreateUserNeverAdmin)$",
     "pkgs": ["./internal/store"]},
    {"id": "MUT11", "file": "internal/store/users.go",
     "old": "VALUES (?,?, 'user', ?)",
     "new": "VALUES (?,?, 'admin', ?)",
     "desc": "注册路径角色变为 admin 提权",
     "tests": r"^(TestCreateUserNeverAdmin|TestEnsureBootstrapAdmin|TestRegisterConcurrentOnlyUsersNoPrivilege|TestBootstrapAdminStartupSyncAndSquatProtection)$",
     "pkgs": ["./internal/store", "./internal/api"]},
]


def metric_m03(env, tmp_root):
    """临时源副本中对关键判定做变异并运行相关测试，计算杀死率 PIT（百分制）。"""
    copy_dir = tmp_root / "mut-server"
    shutil.copytree(REPO / "server", copy_dir)
    survivors = []
    killed = 0
    errors = []
    total = len(MUTANTS)
    per_mutant = []
    for mut in MUTANTS:
        target = copy_dir / Path(mut["file"])
        original = target.read_text(encoding="utf-8")
        occurrences = original.count(mut["old"])
        if occurrences != 1:
            errors.append(f"{mut['id']}: expected 1 occurrence, found {occurrences}")
            per_mutant.append({"id": mut["id"], "status": "error",
                               "detail": f"occurrences={occurrences}"})
            continue
        try:
            target.write_text(original.replace(mut["old"], mut["new"], 1), encoding="utf-8")
            res = run_cmd(["go", "test", *mut["pkgs"], "-count=1", "-run", mut["tests"]],
                          cwd=copy_dir, env=env, timeout=180)
            build_failed = ("[build failed]" in res["out"]) or ("build failed" in res["out"])
            is_killed = res["rc"] != 0 and not build_failed
            if is_killed:
                killed += 1
                status = "killed"
            elif res["rc"] != 0:
                status = "error"
                errors.append(f"{mut['id']}: build failed: {tail(res['out'], 300)}")
            else:
                status = "survived"
                survivors.append(mut["id"])
            per_mutant.append({"id": mut["id"], "desc": mut["desc"], "file": mut["file"],
                               "status": status, "exit_code": res["rc"],
                               "output_tail": tail(res["out"], 200) if res["rc"] != 0 else ""})
        finally:
            target.write_text(original, encoding="utf-8")
        log(f"{mut['id']} ({mut['desc']}): {per_mutant[-1]['status']}")
    pit = round(100.0 * killed / total, 2) if total else 0.0
    return pit, {
        "mutants_total": total,
        "mutants_killed": killed,
        "mutants_survived": survivors,
        "mutants_error": errors,
        "PIT": pit,
        "results": per_mutant,
    }


def cmd_metrics():
    env = _find_toolchain()
    tmp_root = scratch_dir("skillhub-gate-metrics-")
    env = go_tmp_env(env, tmp_root)
    cases = []
    metrics = {}
    try:
        # M01 低压接口与持续性实测
        try:
            m01, m01_ev = metric_m01(env, tmp_root)
        except Exception as exc:  # noqa: BLE001
            m01, m01_ev = None, {"error": f"exception: {exc}"}
        if m01 is None:
            cases.append({"id": "M01", "status": "fail", "detail": f"load test error: {m01_ev}",
                          "evidence": m01_ev})
        else:
            ok_rate = m01["errorRate"] < 0.01
            ok_p95 = m01["p95"] < 800
            cases.append({
                "id": "M01",
                "status": "pass" if (ok_rate and ok_p95) else "fail",
                "detail": f"requests={m01['requests']} elapsed={m01['elapsed_s']}s errorRate={m01['errorRate']} "
                          f"p95={m01['p95']}ms rss={m01['rss_mb']}MB",
                "evidence": {"measurement": m01, "thresholds": {"errorRate": "<0.01", "p95": "<800ms"},
                             "raw": m01_ev},
            })
            metrics.update({"errorRate": m01["errorRate"], "p95": m01["p95"],
                            "requests": m01["requests"], "elapsed_s": m01["elapsed_s"],
                            "rss_mb": m01["rss_mb"]})
        log(f"M01: {cases[-1]['status']} - {cases[-1]['detail']}")

        # M02 覆盖率
        try:
            cov, cov_ev = metric_m02(env, tmp_root)
        except Exception as exc:  # noqa: BLE001
            cov, cov_ev = None, {"error": f"exception: {exc}"}
        if cov is None:
            cases.append({"id": "M02", "status": "fail", "detail": f"coverage error: {cov_ev}",
                          "evidence": cov_ev})
        else:
            cases.append({
                "id": "M02",
                "status": "pass" if cov >= 80.0 else "fail",
                "detail": f"coverage={cov}% ({cov_ev['statements_covered']}/{cov_ev['statements_total']} stmts) threshold>=80%",
                "evidence": {"measurement": cov_ev, "threshold": ">=80"},
            })
            metrics["coverage"] = cov
        log(f"M02: {cases[-1]['status']} - {cases[-1]['detail']}")

        # M03 变异测试
        try:
            pit, mut_ev = metric_m03(env, tmp_root)
        except Exception as exc:  # noqa: BLE001
            pit, mut_ev = None, {"error": f"exception: {exc}"}
        if pit is None:
            cases.append({"id": "M03", "status": "fail", "detail": f"mutation error: {mut_ev}",
                          "evidence": mut_ev})
        else:
            cases.append({
                "id": "M03",
                "status": "pass" if pit >= 70.0 else "fail",
                "detail": f"PIT={pit}% killed={mut_ev['mutants_killed']}/{mut_ev['mutants_total']} "
                          f"survived={mut_ev['mutants_survived']} threshold>=70%",
                "evidence": {"measurement": mut_ev, "threshold": ">=70"},
            })
            metrics["PIT"] = pit
        log(f"M03: {cases[-1]['status']} - {cases[-1]['detail']}")
    finally:
        rm_tree(tmp_root)
    write_report(cases, metrics)
    return 0 if all(c["status"] == "pass" for c in cases) else 1


# ------------------------------------------------------------------ main


def main():
    parser = argparse.ArgumentParser(description="skill-hub admin gate adapter")
    parser.add_argument("stage", choices=["unit", "journey", "deploy", "metrics"])
    args = parser.parse_args()
    if args.stage == "unit":
        return cmd_unit()
    if args.stage == "journey":
        return cmd_journey()
    if args.stage == "deploy":
        return cmd_deploy()
    return cmd_metrics()


if __name__ == "__main__":
    sys.exit(main())
