# skill-hub 性能基线（JMeter 5.6.3）

> ⚠️ 安全红线先读 §4。本目录所有脚本默认只打**本地隔离实例** `http://localhost:18081`。

## 1. 文件清单

| 文件 | 用途 |
|---|---|
| `perf-read.jmx` | 只读基线：列表(20 VU)/搜索(10 VU)/详情链(10 VU)，180s |
| `perf-write-iso.jmx` | 写基线（隔离专用）：注册(10 VU·每线程1次)+登录发布(10 VU)，180s |
| `run-perf.ps1` | 运行器：跑 JMeter CLI + 解析 statistics.json + SLO 阈值判定 |
| `seed-local.ps1` | 起本地隔离实例 + 种子数据；`-Stop` 收尾清理 |
| `.gitignore` | 忽略 `.perf-data/`、`results/` 等本地产物 |

依赖：`pwsh` 7+、JDK17（环境变量 `JAVA_HOME` 或 `-JavaHome`）、JMeter 5.6.3（环境变量 `JMETER_HOME` 或 `-JMeterHome`）、`go`、`git`、`curl.exe`（Win10+ 自带）。

## 2. 场景与接口（源码核对过的契约）

| 场景 | 请求 | 期望 | 说明 |
|---|---|---|---|
| 01-list-skills | `GET /api/v1/skills?page=R(1-3)&size=20` | 200 + `$.total` 存在 | 列表分页 |
| 02-search-skills | `GET /api/v1/skills?query=R(4)` | 200 | FTS5 trigram 命中走 FTS，未命中降级 LIKE 全扫 |
| 03a~d 详情链 | detail → files → raw/SKILL.md → download?format=zip | 各 200 | 种子技能 perfuser/perf-skill-1 |
| 01-register | `POST /api/v1/auth/register` JSON | 200 | 随机用户名 `perf_<N>_<6位随机>` |
| 02-login | `POST /api/v1/auth/login` JSON | 200 | 每线程 1 次（Once Only），Cookie 由 HTTP Cookie Manager 接管 |
| 03-publish-skill | `POST /api/v1/skills` multipart | 200 | 文件字段名 `package`；发布名每次迭代新生成（`perf_<N>_<8位hex>`），规避 409 version_exists |

服务端事实（写计划设计依据，`server/internal/api/`）：
- 注册/登录/发布成功一律 **200**（无 302）；发布 409=同名版本已存在，401=会话失效。
- **用户名正则 `^[a-z0-9][a-z0-9_-]{2,31}$`（≥3 位）**——任务书草稿里的 `u1` 不合法，种子与 JMX 默认改用 **`perfuser`**（JMX 属性 `seedowner` 可覆盖）。
- register/login 共享**按 IP 令牌桶限流：30 次/分钟、burst 10**（`limiter.go`）。因此：
  - 注册组按"每线程 1 次、ramp-up 拉开"建模（10 次恰好落在 burst 内；持续打注册必吃 429，属服务端预期防护，不应计入错误率）；
  - 登录用 Once Only 控制器每线程只登录一次，之后复用会话 Cookie 循环发布。
- 技能名正则：小写字母/数字/连字符，不以连字符开头结尾；版本号严格 semver `X.Y.Z`。

## 3. 快速开始

```powershell
cd deploy/perf

# 0) 起本地隔离实例 + 种子（成功后保持运行）
./seed-local.ps1

# 1) 冒烟（小 VU 短时长，验证链路）
./run-perf.ps1 -Plan read      -VusOverride 5 -DurationOverride 60
./run-perf.ps1 -Plan write-iso -VusOverride 5 -DurationOverride 60

# 2) 完整基线
./run-perf.ps1 -Plan read        # 20/10/10 VU × 180s
./run-perf.ps1 -Plan write-iso   # 10/10 VU × 180s

# 3) 收尾（杀后端进程 + 删 .perf-data）
./seed-local.ps1 -Stop
```

`run-perf.ps1` 参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| `-Plan` | 必填 | `read` \| `write-iso` |
| `-BaseUrl` | `http://localhost:18081` | 目标基址（write-iso 非本机回环目标默认被硬拦截，见 §4） |
| `-VusOverride N` | 0=不覆盖 | 冒烟用，覆盖所有线程组 VU |
| `-DurationOverride S` | 0=不覆盖 | 冒烟用，覆盖时长（秒） |
| `-P95Ms N` | read 800 / write 2000 | P95 阈值(ms) |
| `-MaxErrorPct N` | 1.0 | 错误率上限(%)，严格小于 |
| `-JMeterHome` / `-JavaHome` | 环境变量 `JMETER_HOME` / `JAVA_HOME` | JMeter / JDK 根目录，缺一不可 |
| `-AllowRemote` | 关 | write-iso 显式放行非本机回环目标（仅限自有隔离实例） |

产物在 `deploy/perf/results/<plan>/`：`results.jtl`（原始样本）、`report/index.html`（HTML 报告）、`report/statistics.json`（阈值判定数据源）。每次运行前自动删旧 jtl、清空 report 目录。

## 4. 安全红线

1. **write-iso 场景绝不打非隔离目标**：注册账号 + 上传技能包会污染目标库（仓库有 acceptance.sh 打生产的事故史）。`run-perf.ps1` 对任何**非本机回环**目标（localhost / 127.x.x.x / ::1 之外）默认拒绝启动；确认是自有隔离实例后可加 `-AllowRemote` 显式放行。
2. **read 场景打生产**：不得超过 **20 VU / 3 分钟**，且需项目负责人知情同意。read 虽是只读，但搜索走 FTS/LIKE 全表扫描，生产上高并发搜索同样构成风险。
3. 种子/压测数据全部落在 `deploy/perf/.perf-data`（SQLite + git 镜像 + 技能包），`-Stop` 一键清除，不碰 `server/data`。

## 5. SLO 与阈值调整

| 场景 | P95 | 错误率 |
|---|---|---|
| read（全部只读采样器） | < 800ms | < 1% |
| write-iso（全部写采样器） | < 2000ms | < 1% |

判定逻辑：对 `report/statistics.json` 中**每个采样器**独立断言，任一超标 `run-perf.ps1` **exit 1**，并在表格中标 FAIL。调整方式：

- 临时：`./run-perf.ps1 -Plan read -P95Ms 500 -MaxErrorPct 0.5`
- 永久：改 `run-perf.ps1` 顶部 `$defaultP95`（read=800 / write=2000）
- VU/时长（不改脚本时）：`jmeter -n -t perf-read.jmx -JvusList=30 -JvusSearch=15 -JvusDetail=15 -Jduration=300 ...`

JMX 可调属性：`protocol/host/port`、`vusList/vusSearch/vusDetail`（read）、`vusReg/vusPub`（write，发布账号只有 perf_1..perf_10，vusPub≤10）、`rampup`、`duration`、`seedowner/seedname`（详情链种子技能）、`pkgfile`（发布上传包路径；`run-perf.ps1` 自动传仓库内 `deploy/sample-package.zip`，直跑 jmeter.bat 需自行指定）。

## 6. 已知边界（评审注意）

- **注册组只有 10 个样本**（限流约束下的建模取舍），错误率粒度=10%/次，P95 基于小样本仅供参考。
- 发布吞吐受 git 子进程（每包 2 仓库 add/commit/tag + hub 提交）限制，属真实生产成本，压出来偏低是预期。
- `seed-local.ps1` 成功后**保持后端运行**（压测需要），与任务书"结束 kill"的差异：改为 `-Stop` 收尾时杀进程+删数据；失败路径仍自动清理。
