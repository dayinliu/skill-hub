# cli/skillhub.py 测试交付报告（cli-tester）

日期：2026-12-15 ｜ 运行环境：Windows 10 / Python 3.12.10 / pytest 8.4.2

## 一、结论

**104 个用例全部通过（104 passed in ~25s）**，其中单元测试 79 个、命令级 e2e 25 个。
首版交付为 90 用例全绿；回归轮针对 Lead 修复的 6 处问题更新 4 个旧用例并新增 14 个回归用例（见第七节）。
未修改 cli/skillhub.py 任何一行；测试全程不触碰真实 ~/.skillhub/config.json。

## 二、新建文件清单

| 文件 | 内容 |
|---|---|
| cli/tests/conftest.py | sys.path 引导（cli 无 __init__.py）；autouse fixture 把 CONFIG_PATH/CONFIG_DIR 重定向到 tmp_path 并清空 SKILLHUB_* 环境变量、no_proxy=* 旁路系统代理；tmp_home（USERPROFILE/HOME 重定向）与 mock_hub fixtures |
| cli/tests/mock_server.py | 纯标准库假 skill-hub 服务（ThreadingHTTPServer 随机端口）：可编程响应（搜索/详情/latest/download、4xx/5xx、原始字节）、请求记录（path/query/headers）、make_zip 内存 zip 构造、free_tcp_port |
| cli/tests/test_cli.py | 72 个单元用例：_split_ref、_safe_members、_target_dir、_print_skills、config 读写、base_url/auth_headers 优先级、argparse 分发与非法用法、token/url set 落盘、api_get（进程内 + mock） |
| cli/tests/test_e2e.py | 18 个命令级 e2e：真实子进程 `python cli/skillhub.py` + mock 服务；USERPROFILE/HOME 重定向实现配置隔离；覆盖 search/info/install/token/url 五命令与退出码 |
| cli/tests/TEST-REPORT.md | 本报告 |

运行方式（与 docs/testing-policy.md 约定一致）：`cd cli && python -m pytest tests -v`

## 三、用例覆盖概要

- **_split_ref**：正常 / 嵌套名保留原样 / 无斜杠 / 空 owner / 空 name / 纯斜杠（后四类断言 SystemExit code=1 + ERROR 文案）
- **_safe_members**：根目录 SKILL.md、单层顶层目录、多顶层目录时选中含 SKILL.md 的（排序遍历）、根优先于目录、目录条目跳过、`../` 穿越（首段/中段）、绝对路径、反斜杠（stub 驱动，见平台事实）、无 SKILL.md、SKILL.md 层级过深、`a..b` 合法（按段精确匹配）
- **_target_dir**：--dir 覆盖、~ 展开、SKILLHUB_SKILLS_DIR 环境变量（存在与否均可）、~ 展开、默认回退 ~/.skillhub/skills、优先 ~/.dsh/skills、回退 ~/.claude/skills、dsh > claude、--dir > env
- **_print_skills**：空列表"(无结果)"、字段格式、owner_name 回退、缺省占位符 `?`/`v-`、描述截断 60 字符、多行各占一行
- **config**：save→load 往返（含中文）、建目录建文件、缺失/坏 JSON/空文件 → {}、覆盖写
- **base_url / auth_headers**：env > config > 内置默认、尾部斜杠剥离、空字符串 env 视为未设置、token 同序规则
- **argparse**：五命令分发与默认值、8 种非法用法退出码 2、token/url set 写盘集成（写的是隔离路径）
- **api_get**：JSON 解析、UA/Authorization 头、query 编码、expect_json=False 原始字节、401→退出码 2、404→退出码 404、连接拒绝→退出码 3
- **e2e**：search 列表+页码（total=45→3 页）+ 请求参数断言、无结果页码、服务不可达退出码 3；info 详情/分类/标签/git clone URL、401→2、404→404、200 非 JSON（已知缺陷记录）；install 成功解压（name 字段决定子目录、2 个文件、sha256）、无 name 字段回退 ref name、--version 跳过 /latest、SKILLHUB_SKILLS_DIR、已存在目录不加 --force 报错且不覆盖、--force 覆盖、坏 zip、download 404、latest 无版本号；token/url set 落盘到重定向 home、url set 后 config 回退链路（不带 SKILLHUB_URL 仍命中 mock）

## 四、发现的 bug / 问题（Lead 已于回归轮全部修复，均有回归测试覆盖）

1. **[安全·中危] install 的 pkg_name 未校验，可逃逸技能目录**（原 skillhub.py:228-231）。
   `name: ../evil` → 逃逸 target_root；`name: C:/evil` → 绝对路径直写；`name: a/b` → 任意嵌套。
   **已修复**：白名单 `^[A-Za-z0-9][A-Za-z0-9._-]*$` 且排除 `.`/`..`，校验在建目录/解压之前。
   回归：e2e `test_install_rejects_unsafe_pkg_name`（5 种非法名 + 磁盘无写入断言）、`test_install_accepts_valid_dotted_name`。
2. **[健壮性] HTTP 200 但响应体非 JSON 时未捕获 JSONDecodeError**（api_get）。
   **已修复**：优雅 `_die("...不是合法 JSON...", 1)`。
   回归：e2e `test_non_json_200_graceful_exit`（退出码 1、stdout 含文案、stderr 干净）、单测 `test_non_json_200_exits_1`。
3. **[健壮性] load_config 对"合法 JSON 但非 dict"不防御**。
   **已修复**：非 dict 返回 {}，base_url/auth_headers 正常回退。
   回归：单测 `test_load_non_dict_json_returns_empty_dict`（数组/字符串/数字/null ×4）、`test_non_dict_config_falls_back_to_default_url`。
4. **[观察·设计取舍] 退出码直接复用 HTTP 状态码**。
   **已修复**：通用 HTTP 错误统一退出码 1（401→2、连接失败→3 不变），消息仍含 'HTTP 404' 状态字样。
   回归：单测 `test_http_404_exits_1_with_status_text`、e2e info 404 与 install download 404 两用例同步更新。
5. **[观察] _safe_members 跳过目录条目的安全检查**。
   **已修复**：目录条目（'xx/' 结尾）先做不安全路径检查再跳过（root 判定仍忽略目录条目）。
   回归：单测 `test_unsafe_directory_entry_dies`（`evil/../x/` 目录条目被拒）。
6. **[观察] install --force 遇同名"文件"（非目录）抛未捕获 NotADirectoryError**。
   **已修复**：isdir 判断后分别走 rmtree / os.remove。
   回归：e2e `test_install_force_removes_same_name_file`（同名文件被替换为目录且内容正确）。

## 五、平台事实（影响测试设计，非 CLI bug）

Python 3.12 的 zipfile 在 Windows 上**写入端与读取端**都会把条目名中的 `\` 规范为 `/`（ZipInfo.filename 是带规范化 setter 的 property；经手工构造的原始 zip 字节流验证，读取时同样被规范化）。因此 `_safe_members` 的反斜杠检查在 Windows 上经 zipfile 模块不可达（POSIX 上可达）；测试改用 stub namelist 直接驱动该分支（test_backslash_name_dies）。

## 六、未覆盖项与原因

- 网络 timeout=60 挂起路径未测（需长时间挂起的假服务，成本/收益低；URLError 连接拒绝分支已覆盖）
- _target_dir 的 HOMEDRIVE/HOMEPATH 分支未模拟（Windows 常规环境恒有 USERPROFILE）
- token 值本身的有效性语义未测（mock 不校验 token 内容，仅覆盖 401 分支）
- mock 仅支持 GET；CLI 也只发 GET，无缺口
- （原"install name: 逃逸未自动化"与"--force 同名文件未自动化"两项已随回归轮补齐，移除）

## 七、回归轮更新（2026-12-15 下午，Lead 修复 6 处问题后）

**104 passed in 25.44s（`cd cli && python -m pytest tests -q`），0 failed。**

- **更新 4 个旧用例到新行为**：
  - `TestApiGet.test_http_404_exits_1_with_status_text`（原 test_http_404_exits_with_http_status_code）→ 退出码 1 + 'HTTP 404'
  - `TestInfoE2E.test_http_404_exits_1_with_status_text`（原 test_http_404_exits_with_status_code）→ 退出码 1 + 'HTTP 404'
  - `TestInstallE2E.test_install_download_404` → 退出码 1 + 'HTTP 404'
  - `TestInfoE2E.test_non_json_200_graceful_exit`（原 test_non_json_200_currently_crashes）→ 退出码 1、stdout 含'不是合法 JSON'、stderr 为空
- **新增 14 个回归用例**：
  - 单测 7 个：`test_non_json_200_exits_1`；`test_load_non_dict_json_returns_empty_dict`（array/string/number/null ×4）；`test_non_dict_config_falls_back_to_default_url`；`test_unsafe_directory_entry_dies`
  - e2e 7 个：`test_install_rejects_unsafe_pkg_name`（../evil、a/b、C:/evil、.、.. ×5，均断言退出码 1、'非法字符'、目标目录未创建、逃逸路径无写入）；`test_install_accepts_valid_dotted_name`（my.skill_v2-x）；`test_install_force_removes_same_name_file`
- 修复实施中未发现新问题；此前记录的 6 项 bug/观察全部转绿并有回归测试锁定。
