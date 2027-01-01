#!/usr/bin/env python3
"""SkillHub 公开仓库净化导出与敏感信息扫描门禁（仅标准库，兼容 Python 3.8+ / Windows / Linux）。

用途：
    从私有主库的工作区导出一份可公开的快照（不含 git 历史、tasks/ 内部档案、
    内部清理工具、部署工作流与本拒绝清单），在复制前用通用密钥特征与可追加的拒绝清单做扫描门禁；
    命中即拒绝导出（退出码 2），报告与终端输出绝不回显命中的原文片段。

用法：
    python scripts/oss_export.py --out /path/to/skill-hub-public \
        --denylist scripts/oss-denylist.txt --report scan-report.json
    python scripts/oss_export.py --scan-only --denylist scripts/oss-denylist.txt --report scan.json
    python scripts/oss_export.py --check /path/to/skill-hub-public \
        --denylist scripts/oss-denylist.txt --report check-report.json

参数与退出码：
    --out <目录>      导出目标目录，必须不存在或为空目录，且不得位于仓库目录内。
    --scan-only       只扫描导出生成集合，不写出任何导出文件。
    --check <目录>    复验已导出的目录（检查禁用路径是否存在、全量扫描敏感特征）。
    --denylist <文件> 追加拒绝清单正则文件（每行一条正则，# 注释，空行忽略，可多次传入）。
    --report <json>   将扫描/导出报告写入指定 JSON 文件。
    退出码：0 干净通过；2 扫描命中（导出模式不写出文件）；1 参数或环境错误。

使用纪律（三条）：
    1. 先运行 --scan-only 确认扫描结果并审阅命中清单，再执行正式导出（--out）。
    2. 每次导出完成后，必须再运行 --check <导出目录> 对导出产物复验。
    3. 导出产物推送到公开仓库必须由人工另行授权与执行，本脚本绝不执行 git 写操作或推送。
"""

from __future__ import annotations

import argparse
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
from typing import Dict, Iterable, List, Optional, Pattern, Sequence, Tuple
import zipfile

DEFAULT_EXCLUDE_FILES = (
    ".github/workflows/deploy.yml",
    "scripts/oss-denylist.txt",
)
DEFAULT_EXCLUDE_PREFIXES = ("tasks/", "server/cmd/admincleanup/")
DEFAULT_DENYLIST_REL = "scripts/oss-denylist.txt"

ARCHIVE_SUFFIXES = (".zip", ".tar", ".tgz", ".tar.gz")
MAX_ARCHIVE_MEMBER_SIZE = 8 * 1024 * 1024

Rule = Tuple[str, Pattern[str]]
Hit = Dict[str, object]

BUILTIN_PATTERNS: List[Tuple[str, str]] = [
    ("pem-private-key", r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----"),
    ("github-token", r"gh[pousr]_[A-Za-z0-9]{16,}"),
    ("aws-access-key-id", r"AKIA[0-9A-Z]{16}"),
    ("google-api-key", r"AIza[0-9A-Za-z_-]{35}"),
    ("slack-token", r"xox[baprs]-[A-Za-z0-9-]{10,}"),
    ("jwt", r"eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+"),
    ("gitlab-pat", r"glpat-[A-Za-z0-9_-]{16,}"),
    ("openai-api-key", r"sk-[A-Za-z0-9_-]{16,}"),
    ("skillhub-pat", r"shu_[A-Za-z0-9]{16,}"),
]


def builtin_rules() -> List[Rule]:
    return [(name, re.compile(pattern)) for name, pattern in BUILTIN_PATTERNS]


def load_denylist(paths: Iterable[os.PathLike]) -> List[Rule]:
    rules: List[Rule] = []
    for path in paths:
        p = Path(path)
        try:
            content = p.read_text(encoding="utf-8-sig", errors="replace")
        except OSError as exc:
            raise ValueError(f"无法读取拒绝清单 {p}: {exc}") from exc
        for lineno, raw in enumerate(content.splitlines(), start=1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            try:
                rules.append((f"denylist:{lineno}", re.compile(line)))
            except re.error as exc:
                raise ValueError(f"拒绝清单 {p} 第 {lineno} 行正则无效: {exc}") from exc
    return rules


def normalize_rel(path: str) -> str:
    return path.replace("\\", "/")


def is_excluded(rel_path: str) -> bool:
    rel = normalize_rel(rel_path).lstrip("/")
    if rel in DEFAULT_EXCLUDE_FILES:
        return True
    return any(rel.startswith(prefix) for prefix in DEFAULT_EXCLUDE_PREFIXES)


def filter_export_files(
    repo_files: Iterable[str],
    denylist_rel_paths: Iterable[str] = (),
) -> Tuple[List[str], List[str]]:
    included: List[str] = []
    excluded: List[str] = []
    deny_rel = {normalize_rel(p).lstrip("/") for p in denylist_rel_paths}
    for raw in repo_files:
        rel = normalize_rel(raw).lstrip("/")
        if not rel:
            continue
        if is_excluded(rel):
            excluded.append(rel)
        else:
            included.append(rel)
    included = sorted(set(included))
    excluded = sorted(set(excluded))
    leaked = [rel for rel in included if rel in deny_rel or rel == DEFAULT_DENYLIST_REL]
    if leaked:
        raise ValueError(f"拒绝清单文件不得出现在导出集合中: {', '.join(leaked)}")
    return included, excluded


def _git(repo_root: Path, args: Sequence[str]) -> bytes:
    proc = subprocess.run(
        ["git", *args],
        cwd=str(repo_root),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise RuntimeError(f"git {' '.join(args)} 失败: {err}")
    return proc.stdout


def find_repo_root(start: Optional[Path] = None) -> Path:
    cwd = start or Path.cwd()
    proc = subprocess.run(
        ["git", "rev-parse", "--show-toplevel"],
        cwd=str(cwd),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError("当前目录不在 git 仓库内")
    return Path(proc.stdout.decode("utf-8", errors="replace").strip()).resolve()


def list_repo_files(repo_root: Path) -> List[str]:
    out = _git(repo_root, ["ls-files", "-z", "--cached", "--others", "--exclude-standard"])
    files: List[str] = []
    for item in out.split(b"\x00"):
        if item:
            files.append(normalize_rel(os.fsdecode(item)))
    return files


def collect_git_info(repo_root: Path) -> Tuple[Optional[str], bool]:
    try:
        head = _git(repo_root, ["rev-parse", "HEAD"]).decode("utf-8", errors="replace").strip()
    except RuntimeError:
        head = None
    try:
        dirty = bool(_git(repo_root, ["status", "--porcelain"]).strip())
    except RuntimeError:
        dirty = False
    return head, dirty


def _make_hit(rule: str, path: str, line: Optional[int], member: Optional[str] = None) -> Hit:
    hit: Hit = {"rule": rule, "path": path, "line": line}
    if member is not None:
        hit["member"] = member
    return hit


def scan_text(
    text: str,
    rel_path: str,
    rules: Sequence[Rule],
    member: Optional[str] = None,
) -> List[Hit]:
    hits: List[Hit] = []
    seen = set()
    for rule_name, pattern in rules:
        for match in pattern.finditer(text):
            line_no = text.count("\n", 0, match.start()) + 1
            key = (rule_name, line_no)
            if key in seen:
                continue
            seen.add(key)
            hits.append(_make_hit(rule_name, rel_path, line_no, member))
    return hits


def scan_bytes(
    data: bytes,
    rel_path: str,
    rules: Sequence[Rule],
    member: Optional[str] = None,
    skip_binary: bool = True,
) -> List[Hit]:
    if skip_binary and b"\x00" in data:
        return []
    text = data.decode("utf-8", errors="replace")
    return scan_text(text, rel_path, rules, member=member)


def is_archive_path(path: str) -> bool:
    lower = path.lower()
    return lower.endswith(ARCHIVE_SUFFIXES)


def _scan_zip(
    data: bytes,
    rel_path: str,
    rules: Sequence[Rule],
    max_member_size: int,
) -> List[Hit]:
    hits: List[Hit] = []
    with zipfile.ZipFile(io.BytesIO(data)) as zf:
        for info in zf.infolist():
            if info.is_dir():
                continue
            member_name = info.filename
            if info.file_size > max_member_size:
                hits.append(_make_hit("oversized-archive-member", rel_path, None, member_name))
                continue
            try:
                with zf.open(info) as fh:
                    payload = fh.read(max_member_size + 1)
            except (OSError, RuntimeError, EOFError, zipfile.BadZipFile):
                continue
            if len(payload) > max_member_size:
                hits.append(_make_hit("oversized-archive-member", rel_path, None, member_name))
                continue
            hits.extend(scan_bytes(payload, rel_path, rules, member=member_name))
    return hits


def _scan_tar(
    data: bytes,
    rel_path: str,
    rules: Sequence[Rule],
    max_member_size: int,
) -> List[Hit]:
    hits: List[Hit] = []
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:*") as tf:
        for member_info in tf.getmembers():
            if not member_info.isfile():
                continue
            member_name = member_info.name
            if member_info.size > max_member_size:
                hits.append(_make_hit("oversized-archive-member", rel_path, None, member_name))
                continue
            fh = tf.extractfile(member_info)
            if fh is None:
                continue
            with fh:
                payload = fh.read(max_member_size + 1)
            if len(payload) > max_member_size:
                hits.append(_make_hit("oversized-archive-member", rel_path, None, member_name))
                continue
            hits.extend(scan_bytes(payload, rel_path, rules, member=member_name))
    return hits


def scan_archive(
    data: bytes,
    rel_path: str,
    rules: Sequence[Rule],
    max_member_size: int = MAX_ARCHIVE_MEMBER_SIZE,
) -> List[Hit]:
    lower = rel_path.lower()
    try:
        if lower.endswith(".zip"):
            if zipfile.is_zipfile(io.BytesIO(data)):
                return _scan_zip(data, rel_path, rules, max_member_size)
            return scan_bytes(data, rel_path, rules)
        if lower.endswith((".tar", ".tgz", ".tar.gz")):
            try:
                return _scan_tar(data, rel_path, rules, max_member_size)
            except (tarfile.TarError, OSError, EOFError):
                return scan_bytes(data, rel_path, rules)
    except (zipfile.BadZipFile, OSError, EOFError):
        return scan_bytes(data, rel_path, rules)
    return scan_bytes(data, rel_path, rules)


def scan_file(
    abs_path: os.PathLike,
    rel_path: str,
    rules: Sequence[Rule],
    max_member_size: int = MAX_ARCHIVE_MEMBER_SIZE,
) -> List[Hit]:
    try:
        data = Path(abs_path).read_bytes()
    except OSError:
        return []
    if is_archive_path(rel_path):
        return scan_archive(data, rel_path, rules, max_member_size=max_member_size)
    return scan_bytes(data, rel_path, rules)


def scan_paths(
    base_dir: Path,
    rel_paths: Sequence[str],
    rules: Sequence[Rule],
) -> List[Hit]:
    hits: List[Hit] = []
    for rel in rel_paths:
        abs_path = base_dir / rel
        if not abs_path.is_file():
            continue
        hits.extend(scan_file(abs_path, rel, rules))
    return hits


def is_within(child: Path, parent: Path) -> bool:
    child_s = os.path.normcase(str(child.resolve()))
    parent_s = os.path.normcase(str(parent.resolve()))
    if child_s == parent_s:
        return True
    return child_s.startswith(parent_s + os.sep)


def validate_out_dir(out_dir: Path, repo_root: Path) -> None:
    resolved_out = out_dir.resolve()
    resolved_repo = repo_root.resolve()
    if is_within(resolved_out, resolved_repo):
        raise ValueError(f"--out 不得位于仓库目录内: {resolved_out}")
    if resolved_out.exists():
        if not resolved_out.is_dir():
            raise ValueError(f"--out 已存在但不是目录: {resolved_out}")
        if any(resolved_out.iterdir()):
            raise ValueError(f"--out 目录非空，拒绝覆盖且不会删除任何内容: {resolved_out}")


def export_files(repo_root: Path, rel_paths: Sequence[str], out_dir: Path) -> List[str]:
    copied: List[str] = []
    out_dir.mkdir(parents=True, exist_ok=True)
    for rel in rel_paths:
        src = repo_root / rel
        if not src.is_file():
            continue
        dst = out_dir / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(str(src), str(dst))
        copied.append(rel)
    return copied


def list_exported_files(check_dir: Path) -> List[str]:
    result: List[str] = []
    for root, dirs, files in os.walk(str(check_dir)):
        dirs[:] = [d for d in dirs if d != ".git"]
        for name in files:
            full = Path(root) / name
            rel = normalize_rel(full.relative_to(check_dir).as_posix())
            result.append(rel)
    return sorted(result)


def check_export_dir(check_dir: Path, rules: Sequence[Rule]) -> Tuple[List[str], List[Hit]]:
    if not check_dir.is_dir():
        raise ValueError(f"--check 目录不存在或不是目录: {check_dir}")
    files = list_exported_files(check_dir)
    hits: List[Hit] = []
    for rel in files:
        if is_excluded(rel) or rel == DEFAULT_DENYLIST_REL:
            hits.append(_make_hit("forbidden-excluded-path", rel, None))
    hits.extend(scan_paths(check_dir, files, rules))
    return files, hits


def format_hit_line(hit: Hit) -> str:
    rule = str(hit.get("rule", ""))
    path = str(hit.get("path", ""))
    if "member" in hit and hit["member"] is not None:
        line = hit.get("line")
        suffix = f" 成员={hit['member']}" + (f" 行={line}" if line is not None else "")
        return f"[命中] 规则={rule} 文件={path}{suffix}"
    line = hit.get("line")
    loc = f" 行={line}" if line is not None else ""
    return f"[命中] 规则={rule} 文件={path}{loc}"


def write_report(report_path: Optional[Path], report: Dict[str, object]) -> None:
    if report_path is None:
        return
    report_path.parent.mkdir(parents=True, exist_ok=True)
    report_path.write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="SkillHub 公开快照净化导出与敏感信息扫描门禁（不回显命中原文）。"
    )
    parser.add_argument("--out", help="导出目标目录（必须不存在或为空，且不在仓库内）")
    parser.add_argument("--scan-only", action="store_true", help="仅扫描导出生成集合，不写出文件")
    parser.add_argument("--check", metavar="DIR", help="复验已导出的目录")
    parser.add_argument(
        "--denylist",
        action="append",
        default=[],
        help="追加拒绝清单正则文件，可多次指定",
    )
    parser.add_argument("--report", metavar="JSON", help="输出 JSON 报告路径")
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    for stream in (sys.stdout, sys.stderr):
        reconfigure = getattr(stream, "reconfigure", None)
        if callable(reconfigure):
            try:
                reconfigure(encoding="utf-8", errors="replace")
            except (OSError, ValueError):
                pass
    parser = build_parser()
    args = parser.parse_args(argv)

    try:
        if args.scan_only and args.check:
            raise ValueError("--scan-only 与 --check 不能同时使用")
        if not args.scan_only and not args.check and not args.out:
            raise ValueError("导出模式必须指定 --out（或使用 --scan-only / --check）")

        repo_root = find_repo_root()
        out_dir: Optional[Path] = None
        if args.out:
            out_dir = Path(args.out)
            if not args.scan_only and not args.check:
                validate_out_dir(out_dir, repo_root)

        rules = builtin_rules()
        denylist_files = list(args.denylist)
        if denylist_files:
            rules.extend(load_denylist(denylist_files))

        source_head, dirty = collect_git_info(repo_root)
        report_path = Path(args.report) if args.report else None

        if args.check:
            check_dir = Path(args.check)
            files, hits = check_export_dir(check_dir, rules)
            report: Dict[str, object] = {
                "mode": "check",
                "sourceHead": source_head,
                "dirty": dirty,
                "fileCount": len(files),
                "excluded": [],
                "hits": hits,
                "clean": not hits,
            }
            write_report(report_path, report)
            for hit in hits:
                print(format_hit_line(hit))
            if hits:
                print(f"复验未通过：共 {len(hits)} 处命中。")
                return 2
            print(f"复验通过：{len(files)} 个文件干净。")
            return 0

        repo_files = list_repo_files(repo_root)
        deny_rel_paths: List[str] = [DEFAULT_DENYLIST_REL]
        for dl in denylist_files:
            dl_path = Path(dl).resolve()
            if is_within(dl_path, repo_root):
                deny_rel_paths.append(dl_path.relative_to(repo_root.resolve()).as_posix())
        included, excluded = filter_export_files(repo_files, deny_rel_paths)

        hits = scan_paths(repo_root, included, rules)
        if hits:
            report = {
                "mode": "scan-only" if args.scan_only else "export",
                "sourceHead": source_head,
                "dirty": dirty,
                "fileCount": 0 if not args.scan_only else len(included),
                "candidateCount": len(included),
                "excluded": excluded,
                "hits": hits,
                "clean": False,
            }
            write_report(report_path, report)
            for hit in hits:
                print(format_hit_line(hit))
            print(f"扫描命中 {len(hits)} 处，拒绝导出。")
            return 2

        if args.scan_only:
            report = {
                "mode": "scan-only",
                "sourceHead": source_head,
                "dirty": dirty,
                "fileCount": len(included),
                "candidateCount": len(included),
                "excluded": excluded,
                "hits": [],
                "clean": True,
            }
            write_report(report_path, report)
            print(f"扫描通过：候选 {len(included)} 个文件 0 命中（未写出导出文件）。")
            return 0

        assert out_dir is not None
        validate_out_dir(out_dir, repo_root)
        copied = export_files(repo_root, included, out_dir)
        report = {
            "mode": "export",
            "sourceHead": source_head,
            "dirty": dirty,
            "fileCount": len(copied),
            "candidateCount": len(included),
            "excluded": excluded,
            "hits": [],
            "clean": True,
        }
        write_report(report_path, report)
        print(f"导出完成：共 {len(copied)} 个文件 -> {out_dir}")
        return 0
    except (ValueError, RuntimeError) as exc:
        print(f"[错误] {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
