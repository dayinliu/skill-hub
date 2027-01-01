# skill-hub 测试策略与团队约定

> 生效日期：2026-12-15。本文档是 skill-hub 仓库的长期约定，所有后续功能开发必须遵守。

## 一、核心约定（不可协商）

1. **每个功能必须同时具备单元测试和 e2e 测试**，没有测试的功能视为未完成。
2. **测试由独立 agent 编写**：功能实现者（无论 Lead 还是 teammate）不负责为自己的代码编写测试；每次功能实现后，必须派出一个独立的 test agent（如 `go-tester` / `web-tester`）阅读实现代码并补齐两级测试。实现者与测试者分离，避免自我验证偏差。
3. **测试不过不准合入**：`go test ./...` 与 `npm run test:unit`、`npm run test:e2e` 全绿是提交前置条件。
4. **修 bug 必须先写失败测试**：复现 bug 的回归测试先行，再修复，测试转绿后提交。

## 二、测试分层

| 层级 | 范围 | 工具 | 位置 | 运行 |
|---|---|---|---|---|
| Go 单元测试 | auth、store、limiter、ingest、model 等纯逻辑 | `go test` 原生 | 与源码同目录 `*_test.go` | `cd server && go test ./...` |
| Go API 集成/e2e | 路由→handler→store 全链路（httptest） | `httptest` + `gin` | `server/internal/api/*_test.go` | `cd server && go test ./...` |
| 前端单元测试 | utils、api 层、pinia store、组件 | Vitest + @vue/test-utils + jsdom | `web/tests/unit/**/*.spec.ts` | `cd web && npm run test:unit` |
| 前端 e2e | 真实浏览器走真实前后端的用户流程 | Playwright（chromium） | `web/tests/e2e/*.spec.ts` | `cd web && npm run test:e2e` |
| CLI 测试 | `cli/skillhub.py` 可测逻辑 | pytest | `cli/tests/` | `cd cli && python -m pytest` |
| 运维脚本测试 | 快照导出、部署流程与压测目标限制 | unittest、Bash、PowerShell | `tests/test_*.py` | `python -m unittest discover -s tests -p 'test_*.py'` |
| 隔离部署与门禁 | 真实镜像/SQLite 卷、旧库升级、并发与低压/覆盖率/变异 | Python 标准库 + Docker + Go | `tests/admin_gate.py` | `python tests/admin_gate.py unit\|journey\|deploy\|metrics` |

## 三、e2e 环境说明

- Playwright 通过 `webServer` 自动拉起两个进程：
  - Go 后端：`go run .`（每次运行 `mkdtemp` 生成的全新系统临时目录 `DATA_DIR`，`GIN_MODE=test`）
  - 前端：`vite dev`（`SKILLHUB_API` 注入代理目标指向后端）
- **端口约定**：默认后端 18080、前端 15173；本机 18080 可能被其他服务占用，因此支持环境变量 `SKILLHUB_E2E_API_PORT` / `SKILLHUB_E2E_WEB_PORT` 注入隔离自定义端口（门禁脚本自动选择空闲端口；正常本地开发仍走 8080）。
- **预置管理员（2026-12 起）**：注册不再自动提权，e2e 不再依赖首注册管理员。`playwright.config.ts` 每次运行动态生成管理员凭据并通过 `BOOTSTRAP_ADMIN_USERNAME/PASSWORD` 注入后端；`global-setup.ts` 用该凭据真实登录并校验 `role=admin`、创建 PAT 调 `/admin/stats` 返回 200，再注册普通用户并校验 `role=user` 且访问 `/admin/stats` 返回 403。测试不依赖首注册或任何已有数据。
- e2e 其余数据通过 UI/API 注册随机用户名；后端限流（burst 10）由 helpers 内置 429 等待重试兜底。
- 下载用例（`skills.spec.ts`）在受限 Windows 宿主上若 Chromium 下载管理器取消落盘，则通过拦截页面真实下载请求读取服务端响应，保留对 Content-Disposition 文件名、HTTP 200 与 ZIP 结构/内容的全部断言，不放宽校验。
- `.e2e-data/` 与 `test-results/`、`playwright-report/` 已加入 `.gitignore`；`admin.env` 亦已忽略，凭据不进仓库/镜像/构建上下文。
- Playwright chromium 安装需走镜像：`$env:PLAYWRIGHT_DOWNLOAD_HOST='https://cdn.npmmirror.com/binaries/playwright'; npx playwright install chromium`（官方 CDN 在当前网络不可达）。

## 三之二、唯一环境管理员（AC1/AC2）测试约定

- **U01 Go 全测**（`cd server && go test ./...`）必须覆盖：新库/并发注册只产生 user、未配置不赋权；启动同步创建/收敛唯一管理员；旧库同名普通用户安全拒绝（不接管）；旧管理员降级且数据保留；失权/凭据轮换/禁用恢复撤销旧会话与 PAT；重启幂等；事务失败整体回滚；API 403/401 权限边界；持久化与重新打开数据库。覆盖率统计改动管理逻辑（`store/bootstrap_admin.go` 全文件 + `store/users.go:CreateUser`），门禁阈值 ≥80%。
- **D01/D02 隔离部署实测**（`python tests/admin_gate.py deploy`）：从当前源码构建镜像，绑定临时宿主机卷，预置旧库后实测登录、新旧权限、数据保留、凭据失效、重启持久化、时区（`Asia/Shanghai`/`+0800`）、健康检查与配置错误（同名冲突拒绝启动并恢复、云端 compose 缺 `admin.env` 失败）；空口令配置防提权、凭据轮换撤销、并发注册一致性、失败恢复。发布脚本 `deploy/cloud/skillhub-release` 的 `require_admin_env` 以真实 bash 做行为回归：空引号（`""`/`''`）与重复键（compose 取最后一个赋值，末行为空）导致的空口令放行缺陷已在实现侧修复，对应回归用例（空引号双/单引号、重复键末行空拒绝、重复键末行非空放行）保持启用且必须全绿，不配置忽略/不放宽断言。
- **验收脚本**（`deploy/acceptance.sh` / `acceptance-iso.sh`）：`acceptance-iso.sh` 启动一次性容器时随机注入预置管理员并传给 `acceptance.sh`（口令不回显）；`acceptance.sh` 断言首注册/普通用户 `role=user` 且 admin API 403、已配置管理员用户名不可抢注（409）、预置管理员登录后可访问管理接口。
- **测试凭据纪律**：本次新增/整改用例的口令（预置管理员、修改密码回归、验收脚本等）一律每次运行动态随机生成；禁止写入真实凭据或可被密钥扫描误判的固定口令字面量，不以任何方式回显/记录口令；临时数据库、临时卷、容器与进程均在用例结束时清理。
- **门禁适配 `tests/admin_gate.py`**：参数 `unit`（U01–U03）、`journey`（B01 Playwright 全量，隔离自定义端口与预置管理员）、`deploy`（D01/D02，输出实测严重失败数 `critical`）、`metrics`（M01 低压持续接口实测：errorRate<1%、p95<800ms；M02 覆盖率 ≥80%；M03 临时源副本变异杀死率 PIT ≥70%）。各参数分步执行，通过 `T3_TEST_REPORT` 输出/合并 JSON（`cases[{id,status,detail,evidence}]` 与 `metrics`）；任一用例失败退出非零，所有指标取自真实命令输出，禁止伪造或弱化断言。受限宿主系统 `%TEMP%` 不可写时，脚本基于本次运行的临时 scratch 目录显式设置 `GOTMPDIR` 并同步 `TMP`/`TEMP` 后再执行 Go 子进程（构建/测试/变异），结束后清理临时目录，避免 `go: creating work dir ... Access is denied`。

## 四、新功能开发流程（含测试 agent 分工）

```
1. Lead/实现者实现功能代码（不含测试）
2. Lead 派出独立 test agent，指明：功能范围、涉及文件、验收路径
3. test agent 阅读实现 → 补单元测试 + e2e 测试 → 本地跑绿
4. Lead 审查测试质量（断言是否真实覆盖行为边界）并跑全量测试
5. 全绿后才允许提交
```

## 五、覆盖基线

- 新增/修改的包级函数（纯逻辑）：单测覆盖正常路径 + 至少 1 个边界/异常路径。
- 每个 REST 端点：至少 1 条集成测试（鉴权、参数校验、正常路径）。
- 每个用户可见功能：至少 1 条 Playwright e2e（注册→登录→操作→断言可见结果）。

## 六、第二阶段路线图（企业级补强，按优先级）

单元 + e2e 已就位，真实企业项目还需以下测试类型，按投入产出比分阶段引入：

| 优先级 | 类型 | 工具 | 说明 |
|---|---|---|---|
| P0 | 安全扫描 | `govulncheck`、`gosec`、`npm audit --audit-level=high` | 进 CI 门禁；测试 agent 已实际发现 CLI `install` 路径逃逸（中危）与 npm 依赖漏洞并已全部修复。残留：@vue/test-utils→js-beautify→editorconfig→minimatch 链 4 个 moderate，仅存在于本地测试工具链（不进生产产物），npm 无非破坏性修复路径，接受并跟踪上游 @vue/test-utils 更新 |
| P0 | 模糊测试 | Go 原生 `go test -fuzz` | 针对 `internal/pkg/ingest`（解析不可信 zip/tgz 是最大攻击面）；限流器、API 参数解析次之 |
| P1 | 契约测试 | 基于 OpenAPI/TS 类型对齐 | 防止前后端"各自都绿、联调就炸"；以 Go handler 响应结构为契约源 |
| P1 | 冒烟测试 | 部署后 healthz + 核心流程脚本 | 每次发布后 1 分钟内确认系统存活 |
| P2 | 负载测试 | **JMeter 5.6.3（2026-12-15 已实施，见 deploy/perf/）** | 场景分两类：**读场景**（列表/搜索/下载，SLO P95<800ms/错误率<1%）可打生产（≤20VU/3min 且需项目负责人知情）；**写场景**（注册/发布）只准打隔离实例，严禁直打生产库。运行器 `run-perf.ps1` 解析 statistics.json 断言 SLO，超标 exit 1 可进 CI。**2026-12-15 本地基线**：read 全绿（1221 RPS、P95≤58ms、0% 错误）；write 的 publish **P95 7.0s 超标**（阈值 2000ms）——吞吐饱和于 ~2.5 RPS，根因为每次发布 ~10 个 git 子进程（Windows spawn 成本），待工程侧决策：镜像更新异步化/批量化，或重评写 SLO |
| P2 | 视觉回归 | Playwright 截图对比 | 关键页面（首页/详情/上传）UI 变更防意外 |
| P2 | 可访问性 | axe-core 挂进 e2e | 企业合规常为硬性要求 |
| P3 | 数据库迁移测试 | 旧库快照→升级→断言 | schema 演进出多版本后必须 |
| P3 | 跨浏览器矩阵 | Playwright firefox/webkit | 按真实用户浏览器分布决定 |

每引入一项，更新本表并在对应 agent 的职责中加入执行要求。
