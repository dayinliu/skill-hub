#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""skillhub —— skill-hub 技能包命令行工具（零第三方依赖，Python >= 3.8）

用法:
  skillhub install <owner>/<name> [--version vX.Y.Z] [--dir DIR] [--force]
  skillhub search <keyword> [--page N]
  skillhub info <owner>/<name>
  skillhub token set <TOKEN>
  skillhub url set <BASE_URL>

配置文件: ~/.skillhub/config.json  (0600)
环境变量: SKILLHUB_URL (覆盖服务地址), SKILLHUB_TOKEN (覆盖访问令牌)
"""
import argparse
import hashlib
import io
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
import zipfile

UA = "skillhub-cli/1.0"
CONFIG_DIR = os.path.join(os.path.expanduser("~"), ".skillhub")
CONFIG_PATH = os.path.join(CONFIG_DIR, "config.json")
API_PREFIX = "/api/v1"


# ---------------------------------------------------------------- utilities
def _out(text: str) -> None:
    try:
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")  # type: ignore
    except Exception:
        pass
    print(text)


def _die(msg: str, code: int = 1) -> "None":
    _out("ERROR: " + msg)
    sys.exit(code)


def load_config() -> dict:
    try:
        with io.open(CONFIG_PATH, "r", encoding="utf-8") as f:
            data = json.load(f)
        return data if isinstance(data, dict) else {}
    except Exception:
        return {}


def save_config(cfg: dict) -> None:
    os.makedirs(CONFIG_DIR, exist_ok=True)
    with io.open(CONFIG_PATH, "w", encoding="utf-8") as f:
        json.dump(cfg, f, ensure_ascii=False, indent=2)
    try:
        os.chmod(CONFIG_PATH, 0o600)
    except Exception:
        pass


def base_url() -> str:
    return (os.environ.get("SKILLHUB_URL") or load_config().get("url")
            or "https://skillhub.dylnn.online").rstrip("/")


def auth_headers() -> dict:
    token = os.environ.get("SKILLHUB_TOKEN") or load_config().get("token")
    return {"Authorization": "Bearer " + token} if token else {}


def api_get(path: str, params: dict = None, expect_json: bool = True):
    url = base_url() + API_PREFIX + path
    if params:
        url += "?" + urllib.parse.urlencode(params)
    req = urllib.request.Request(url, headers={"User-Agent": UA, **auth_headers()})
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            data = resp.read()
    except urllib.error.HTTPError as e:
        detail = ""
        try:
            body = json.loads(e.read().decode("utf-8", "replace"))
            detail = body.get("message") or body.get("detail") or ""
        except Exception:
            pass
        if e.code == 401:
            _die("未授权(401)：该资源需要访问令牌，请先执行 `skillhub token set <TOKEN>`"
                 + (" " + detail if detail else ""), 2)
        # 统一退出码 1（HTTP 状态码 ≥256 在 POSIX 上会被 &0xFF 截断，不可直接作退出码）
        _die("HTTP %s: %s" % (e.code, detail or e.reason), 1)
    except urllib.error.URLError as e:
        _die("无法连接服务器 %s：%s" % (base_url(), e.reason), 3)
    if expect_json:
        try:
            return json.loads(data.decode("utf-8", "replace"))
        except ValueError:
            _die("服务端返回了 HTTP 200 但响应体不是合法 JSON（检查服务地址/代理），退出码 1", 1)
    return data


# ---------------------------------------------------------------- commands
def cmd_token_set(args) -> None:
    cfg = load_config()
    cfg["token"] = args.token
    save_config(cfg)
    _out("token 已写入 %s（0600）" % CONFIG_PATH)


def cmd_url_set(args) -> None:
    cfg = load_config()
    cfg["url"] = args.url.rstrip("/")
    save_config(cfg)
    _out("服务地址已设为 %s" % cfg["url"])


def _print_skills(items) -> None:
    if not items:
        _out("(无结果)")
        return
    for s in items:
        owner = s.get("owner") or (s.get("owner_name") or "?")
        _out("%-40s v%-8s ⬇%-6s %s" % (
            "%s/%s" % (owner, s.get("name", "?")),
            s.get("latest_version", "-"),
            s.get("download_count", 0),
            (s.get("description") or "")[:60]))
    _out("")


def cmd_search(args) -> None:
    data = api_get("/skills", {"query": args.keyword, "page": args.page, "size": 20})
    _print_skills(data.get("items", []))
    _out("第 %s/%s 页" % (data.get("page", 1), max(1, (data.get("total", 0) + 19) // 20)))


def cmd_info(args) -> None:
    owner, name = _split_ref(args.ref)
    s = api_get("/skills/%s/%s" % (owner, name))
    _out("名称:     %s/%s" % (owner, s.get("name", name)))
    _out("显示名:   %s" % s.get("display_name", "-"))
    _out("简介:     %s" % s.get("description", "-"))
    _out("版本:     %s" % s.get("latest_version", "-"))
    _out("分类:     %s" % s.get("category", "-"))
    _out("标签:     %s" % ", ".join(s.get("tags", []) or []))
    _out("下载量:   %s" % s.get("download_count", 0))
    _out("作者:     %s" % (s.get("owner") or s.get("owner_name") or owner))
    _out("更新时间: %s" % s.get("updated_at", "-"))
    _out("")
    _out("安装命令:")
    _out("  skillhub install %s/%s" % (owner, s.get("name", name)))
    _out("git 命令:")
    _out("  git clone %s/git/%s/%s.git" % (base_url(), owner, s.get("name", name)))


def _split_ref(ref: str):
    if "/" not in ref:
        _die("技能引用格式应为 <owner>/<name>，收到: %r" % ref)
    owner, name = ref.split("/", 1)
    if not owner or not name:
        _die("技能引用格式应为 <owner>/<name>，收到: %r" % ref)
    return owner, name


def _target_dir(override: str = None) -> str:
    if override:
        return os.path.abspath(os.path.expanduser(override))
    env = os.environ.get("SKILLHUB_SKILLS_DIR")
    if env:
        return os.path.abspath(os.path.expanduser(env))
    home = os.path.expanduser("~")
    for cand in (os.path.join(home, ".dsh", "skills"),
                 os.path.join(home, ".claude", "skills")):
        if os.path.isdir(cand):
            return cand
    return os.path.join(home, ".skillhub", "skills")


def _safe_members(zf: zipfile.ZipFile):
    """返回 zip 内顶层含 SKILL.md 的根前缀（'' 或 'xxx/'），并做安全检查（含目录条目）。"""
    names = zf.namelist()
    roots = set()
    for n in names:
        # 目录条目（'xx/' 结尾）同样参与安全检查，防止 `../x/` 绕过
        if n.startswith("/") or "\\" in n or ".." in n.split("/"):
            _die("zip 内发现不安全路径: %r" % n)
        if n.endswith("/"):
            continue
        parts = n.split("/")
        if len(parts) == 1:
            roots.add("")
        elif len(parts) > 1:
            roots.add(parts[0] + "/")
    for root in ("",) + tuple(sorted(roots)):
        cand = (root + "SKILL.md") if root else "SKILL.md"
        if cand in names:
            return root
    _die("压缩包中未找到 SKILL.md（需位于根目录或唯一顶层目录内）")


def cmd_install(args) -> None:
    owner, name = _split_ref(args.ref)
    if args.version:
        version = args.version
    else:
        latest = api_get("/skills/%s/%s/latest" % (owner, name))
        version = latest.get("version") or latest.get("latest_version")
        if not version:
            _die("服务端未返回最新版本号")
    _out("拉取 %s/%s v%s ..." % (owner, name, version))
    blob = api_get("/skills/%s/%s/download" % (owner, name),
                   {"format": "zip", "version": version}, expect_json=False)

    import tempfile
    with tempfile.TemporaryFile() as tmp:
        tmp.write(blob)
        tmp.seek(0)
        try:
            zf = zipfile.ZipFile(tmp)
        except zipfile.BadZipFile:
            _die("下载内容不是合法 zip（服务端可能返回了错误页），请检查服务地址")
        root = _safe_members(zf)
        pkg_name = None
        with zf.open(root + "SKILL.md") as f:
            head = f.read(4096).decode("utf-8", "replace")
        for line in head.splitlines():
            ls = line.strip()
            if ls.startswith("name:"):
                pkg_name = ls.split(":", 1)[1].strip().strip("\"'")
                break
        pkg_name = pkg_name or name
        # 安全校验：pkg_name 来自不可信的 SKILL.md frontmatter，白名单限制防止
        # `name: ../evil`（目录逃逸）、`name: C:/evil`（绝对路径）、`name: a/b`（任意嵌套）
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", pkg_name) or pkg_name in (".", ".."):
            _die("SKILL.md 的 name 字段含非法字符"
                 "（仅允许字母/数字开头，可含点/连字符/下划线）: %r" % pkg_name)

        target_root = _target_dir(args.dir)
        target = os.path.join(target_root, pkg_name)
        if os.path.exists(target) and not args.force:
            _die("目标目录已存在: %s（使用 --force 覆盖）" % target)
        os.makedirs(target_root, exist_ok=True)
        if os.path.exists(target) and args.force:
            import shutil
            if os.path.isdir(target):
                shutil.rmtree(target)
            else:
                os.remove(target)  # 目标是同名"文件"而非目录时也能覆盖

        count = 0
        for info in zf.infolist():
            rel = info.filename[len(root):] if root else info.filename
            if not rel or rel.endswith("/"):
                continue
            dest = os.path.join(target, *rel.split("/"))
            if not os.path.abspath(dest).startswith(os.path.abspath(target) + os.sep) \
                    and os.path.abspath(dest) != os.path.abspath(target):
                _die("解压路径越界: %r" % info.filename)
            os.makedirs(os.path.dirname(dest), exist_ok=True)
            with zf.open(info) as src, open(dest, "wb") as dst:
                dst.write(src.read())
            count += 1
        zf.close()

    sha = hashlib.sha256(blob).hexdigest()[:12]
    _out("✓ 已安装 %s/%s v%s → %s（%d 个文件, sha256:%s）"
         % (owner, name, version, target, count, sha))
    _out("重启你的 agent 会话后即可使用该技能。")


def main(argv=None) -> None:
    p = argparse.ArgumentParser(prog="skillhub", description="skill-hub 技能包 CLI")
    sub = p.add_subparsers(dest="cmd", required=True)

    pi = sub.add_parser("install", help="拉取并安装技能包到本地技能目录")
    pi.add_argument("ref", help="<owner>/<name>")
    pi.add_argument("--version", help="指定版本（默认最新）")
    pi.add_argument("--dir", help="安装目标目录（默认自动探测 ~/.dsh/skills 或 ~/.claude/skills）")
    pi.add_argument("--force", action="store_true", help="覆盖已存在的目标目录")
    pi.set_defaults(fn=cmd_install)

    ps = sub.add_parser("search", help="搜索技能")
    ps.add_argument("keyword", nargs="?", default="")
    ps.add_argument("--page", type=int, default=1)
    ps.set_defaults(fn=cmd_search)

    pf = sub.add_parser("info", help="查看技能详情")
    pf.add_argument("ref", help="<owner>/<name>")
    pf.set_defaults(fn=cmd_info)

    pt = sub.add_parser("token", help="令牌管理")
    tsub = pt.add_subparsers(dest="tcmd", required=True)
    ts = tsub.add_parser("set", help="写入访问令牌")
    ts.add_argument("token")
    ts.set_defaults(fn=cmd_token_set)

    pu = sub.add_parser("url", help="服务地址管理")
    usub = pu.add_subparsers(dest="ucmd", required=True)
    us = usub.add_parser("set", help="写入服务地址")
    us.add_argument("url")
    us.set_defaults(fn=cmd_url_set)

    args = p.parse_args(argv)
    args.fn(args)


if __name__ == "__main__":
    main()
