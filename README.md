# skill-hub

[![CI](https://github.com/dayinliu/skill-hub/actions/workflows/ci.yml/badge.svg)](https://github.com/dayinliu/skill-hub/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

简体中文 | [English](README.en.md)

多用户 agent 技能包（SKILL.md + 配套脚本/资源目录）托管平台：网页拖拽上传、在线预览/编辑、版本管理与回滚、分类标签搜索、下载统计、收藏评分与榜单推荐；三种取用方式 —— 网页下载 zip/tar.gz、`git clone`（单包 + 全库）、CLI 一条命令安装到本地技能目录。

> 设计文档见 [`docs/`](docs/)：市场调研 · 原型设计 · 架构设计 · 技术选型。

## 项目简介

skill-hub 面向 agent 使用者与作者，提供技能包的发布、发现与分发：

- **作者**：注册后在网页拖拽上传技能包（zip/tgz），在线编辑 SKILL.md 并保存为新版本，支持回滚到任意历史版本；
- **使用者**：按分类/标签/关键词检索，网页预览文件内容，或用 git / CLI 一条命令取用；
- **平台**：只做托管与分发，**永不执行**技能包内容（见[安全模型](#安全模型)）。

## 功能特性

- 网页端：拖拽上传、在线预览/编辑、版本管理与回滚、分类标签搜索、下载统计、收藏与评分、榜单与推荐、明暗主题响应式布局；
- 多用户体系：注册/登录（Argon2id 口令哈希）、个人访问令牌（PAT）、我的技能与我的收藏；
- 私有可见性：技能包可设为私有（仅作者与管理员可见），全库镜像只含公开技能；
- 管理后台：用户管理（角色/状态/口令重置/删除）、技能可见性与删除、平台统计；
- git 只读网关：单技能包仓库与 `hub.git` 全库汇总（smart HTTP，匿名读公开内容）；
- CLI：搜索、详情、安装、令牌与服务地址管理（零第三方依赖，Python ≥ 3.8）。

## 托管实例与获取方式

托管实例：**[https://skillhub.dylnn.online/](https://skillhub.dylnn.online/)**

### 1. 网页下载

在实例上浏览/搜索技能包，详情页直接下载 zip 或 tar.gz；也可一键下载全库汇总包（仅含公开技能）。

### 2. git clone

```bash
git clone https://skillhub.dylnn.online/git/<owner>/<skill>.git   # 单个技能包（tag=版本）
git clone https://skillhub.dylnn.online/git/hub.git               # 全库汇总（skills/<owner>/<name>/…）
```

克隆私有包时按 Git 的交互提示输入用户名和 PAT，避免将 PAT 写入地址和命令历史。注意：URL 上加 `?token=` 对 git 客户端无效（query 会被 smart HTTP 的 service 参数替换），仅供 curl/API 直接调用。平台 git 服务为**只读**（上传一律走网页/API）。

### 3. CLI 安装

```bash
python cli/skillhub.py search <关键词>
python cli/skillhub.py install <owner>/<name>            # 公开包免令牌
SKILLHUB_TOKEN=shu_xxx python cli/skillhub.py install <owner>/<name> --dir ~/.claude/skills
```

目标目录探测顺序：`--dir` > `SKILLHUB_SKILLS_DIR` > `~/.dsh/skills` > `~/.claude/skills` > `~/.skillhub/skills`。

更多子命令：`info <owner>/<name>`（详情）、`token set <TOKEN>`、`url set <BASE_URL>`（配置写入 `~/.skillhub/config.json`，权限 0600）。

## 自托管

### 方式一：docker compose 一体化部署（自带 HTTPS）

需要 Linux、Docker Compose 插件、Bash、curl、Git、Python 3 和 TLS 证书。请在服务器环境中设置 `BOOTSTRAP_ADMIN_PASSWORD`，可用 `BOOTSTRAP_ADMIN_USERNAME` 指定用户名（默认 `admin`）。部署用户需要有权限将 `deploy/data` 的属主设为容器用户 1000:1000。

```bash
git clone https://github.com/dayinliu/skill-hub.git
cd skill-hub
mkdir -p deploy/certs    # 放入 fullchain.pem 与 privkey.pem
: "${BOOTSTRAP_ADMIN_PASSWORD:?请先在服务器环境中设置管理员口令}"
export BOOTSTRAP_ADMIN_PASSWORD BOOTSTRAP_ADMIN_USERNAME
bash deploy/deploy.sh v0.1.0 8088
```

`deploy/deploy.sh [TAG] [WEB_PORT]` 会构建镜像、启动容器、等待健康检查通过，并跑一次一次性隔离容器验收（不触碰生产数据卷）。

也可手动启动（沿用上面的环境变量，不自动跑隔离验收）：

```bash
cd deploy
mkdir -p data && chown 1000:1000 data
TAG=v0.1.0 WEB_PORT=8088 docker compose up -d --build
```

- 证书目录由 `TLS_CERTS_DIR` 挂载（默认 `./certs`，须含 `fullchain.pem` 与 `privkey.pem`）；
- `WEB_PORT` 为宿主机 HTTPS 端口（默认 8088，转发到容器 443；误用 HTTP 访问会自动 301 跳转到 HTTPS）；
- `TAG` 为两个镜像的标签，**回滚 = 改回旧 TAG 重新 `up -d`**，数据卷 `deploy/data` 不动；
- 健康检查端点：`GET /api/v1/healthz`。

### 方式二：云端部署（宿主机 nginx 终止 TLS，`deploy/cloud/`）

容器只监听宿主机回环地址（web 容器映射到回环的 5190 端口），由宿主机 nginx 对外提供 HTTPS：

1. 管理员凭据写入 `deploy/cloud/admin.env`（权限 600，见[管理员初始化](#管理员初始化)），云端 compose 通过 `env_file` 注入，文件缺失时 compose 直接失败；
2. 在服务器的仓库根目录构建并启动云端镜像。也可从 CI 制品执行 `docker load -i images.tar.gz`，跳过两条构建命令并设置 `VERSION=latest`。

   ```bash
   export VERSION="$(git rev-parse HEAD)"
   docker build -f deploy/Dockerfile -t "skillhub-app:$VERSION" .
   docker build -f deploy/Dockerfile.nginx --build-arg NGINX_CONF=deploy/cloud/nginx.conf -t "skillhub-web:$VERSION" .
   mkdir -p deploy/cloud/data && chown 1000:1000 deploy/cloud/data
   docker compose -f deploy/cloud/compose.yaml up -d
   ```

3. **渲染站点模板后安装**（不得把模板原样安装，否则 server_name 与证书路径无效）：

```bash
sed -e 's/__DOMAIN__/hub.example.com/g' \
    -e 's/__CERT_NAME__/hub.example.com/g' \
    deploy/cloud/site.conf.template > /etc/nginx/conf.d/skillhub.conf
nginx -t && systemctl reload nginx
```

`__CERT_NAME__` 须与 `/etc/letsencrypt/live/<证书目录名>/` 的目录名一致。宿主机 nginx 将 443 流量转发到本机回环地址的 5190 端口（具体目标见模板内的 proxy_pass）。

### 发布、健康检查与回滚

- CI 在测试通过后构建 app 和 web 镜像。仅 main 的非 PR 运行上传镜像制品，保留 14 天。
- 生产发布应核对镜像来源与提交号（以 Git 提交号标记镜像，主机核验 SHA-256）；每次升级前停止写入并备份数据；
- 健康检查未通过时恢复原镜像；数据库不会自动降级，新旧版本必须兼容，恢复数据前核对备份时间；
- 管理员凭据文件（如 `admin.env`）权限须为 600，与只写版本号的 `.env` 相互独立，不进仓库、镜像和备份，发布脚本从不改写它，并在任何停机动作前校验其存在且口令非空。

## 管理员初始化

初始管理员**只由服务器环境变量指定**：

- `BOOTSTRAP_ADMIN_USERNAME`：管理员用户名（默认 `admin`）；
- `BOOTSTRAP_ADMIN_PASSWORD`：管理员口令。

行为约定：

- 应用**每次启动**（即每次部署或重启）在开始监听前，把该账号同步为**唯一管理员**：不存在则创建，已存在则同步凭据，并降级其余管理员；被降级账号与换凭据账号的旧会话和 PAT 随之失效，重启幂等；
- **注册不会产生管理员**，包括空库的第一个注册用户——注册一律普通用户；
- 未配置口令时服务跳过管理员同步。新库没有管理员，已有数据库中的管理员权限保持不变；
- `ADMIN_PASSWORD` 是旧别名，仅在 `BOOTSTRAP_ADMIN_PASSWORD` 未设置或为空字符串时生效，**已弃用**；
- 若旧库中有同名普通用户占用了管理员用户名，启动会安全拒绝并提示处理办法（更换 `BOOTSTRAP_ADMIN_USERNAME` 或由 DBA 迁移该账号），绝不自动接管。

生成强口令示例（占位值，请勿照抄）：

```bash
# 生成随机口令后写入 admin.env（权限 600），或在部署环境注入环境变量
openssl rand -base64 24
```

```dotenv
# deploy/cloud/admin.env（600，不进仓库/镜像/备份）
BOOTSTRAP_ADMIN_USERNAME=admin
BOOTSTRAP_ADMIN_PASSWORD=<改成强口令>
```

docker compose 部署同样通过 `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD` 环境变量注入（见 `deploy/docker-compose.yml`）。

## 环境变量

后端（server 进程）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PORT` | `8080` | HTTP 监听端口 |
| `DATA_DIR` | `./data` | 数据目录（SQLite、技能包、git 镜像、下载统计盐） |
| `GIN_MODE` | `release` | Gin 运行模式（`release`/`debug`/`test`） |
| `SKILLHUB_DEV` | 空 | 非空时保留 Gin 默认模式（本地开发用） |
| `STATIC_DIR` | 空 | 非空时由后端直接托管前端构建产物（免 nginx 场景） |
| `BOOTSTRAP_ADMIN_USERNAME` | `admin` | 初始管理员用户名 |
| `BOOTSTRAP_ADMIN_PASSWORD` | 空 | 初始管理员口令。新旧变量均未提供口令时跳过同步 |
| `ADMIN_PASSWORD` | 空 | 旧别名，仅在 `BOOTSTRAP_ADMIN_PASSWORD` 未设置或为空字符串时生效，已弃用 |

编排（`deploy/`）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `TAG` / `VERSION` | `latest` / 必填 | 镜像标签（compose 与云端 compose）；回滚 = 改回旧值重启 |
| `WEB_PORT` | `8088` | 宿主机 HTTPS 端口（→ 容器 443） |
| `TLS_CERTS_DIR` | `./certs` | TLS 证书目录，须含 `fullchain.pem` 与 `privkey.pem` |
| `TZ` | `Asia/Shanghai` | 容器时区 |
| `GOMAXPROCS` / `GOMEMLIMIT` | `1` / `320MiB` | 云端 compose 的资源限制 |

CLI 与测试：

| 变量 | 默认 | 说明 |
|---|---|---|
| `SKILLHUB_URL` | `https://skillhub.dylnn.online` | CLI 服务地址（可被 `url set` 覆盖） |
| `SKILLHUB_TOKEN` | 空 | CLI 访问令牌（私有包需要） |
| `SKILLHUB_SKILLS_DIR` | 空 | CLI 安装目标目录 |
| `SKILLHUB_API` | `http://localhost:8080` | vite dev 代理目标（e2e 注入） |
| `SKILLHUB_E2E_API_PORT` / `SKILLHUB_E2E_WEB_PORT` | `18080` / `15173` | e2e 隔离端口 |

## 本地开发与测试

```bash
# 后端（Go 1.26+，CI 使用 1.27.x）
cd server && go run .          # :8080，数据目录 ./data
# 前端（Node 24）
cd web && npm run dev          # :5173，/api /git 代理到 8080
```

测试命令（与 [AGENTS.md](AGENTS.md)、[docs/testing-policy.md](docs/testing-policy.md) 一致）：

```bash
(cd server && go test ./...)      # Go 单元 + httptest 集成测试
(cd web && npm run test:unit)     # Vitest 单元测试
(cd web && npm run test:e2e)      # Playwright e2e（自动拉起后端与 vite dev）
(cd cli && python -m pytest)      # CLI 测试
python -m unittest discover -s tests -p 'test_*.py'
python tests/admin_gate.py unit   # 其他阶段可将 unit 替换为 journey、deploy 或 metrics
python3 tests/smoke.py [地址]   # 对已部署实例的只读冒烟检查
```

约定：**每个功能必须同时具备单元测试与 e2e 测试，全部测试通过才能提交**；修复 bug 先写失败回归测试再修复。e2e 首次运行需安装 Playwright chromium，受限网络可用 `$env:PLAYWRIGHT_DOWNLOAD_HOST='https://cdn.npmmirror.com/binaries/playwright'; npx playwright install chromium` 走镜像。

## 目录结构

```
.github/         CI 工作流、Issue/PR 模板、dependabot
docs/            设计文档（市场调研/原型/架构/技术选型）与测试约定
server/          Go + Gin 后端（SQLite WAL+FTS5、git smart HTTP 网关）
web/             Vue 3 + Vite + Element Plus 前端
cli/             零依赖 Python CLI（skillhub.py）
deploy/          Dockerfile / docker-compose / nginx / 云端发布 / 压测脚本
scripts/         开源导出与净化扫描工具（oss_export.py）
tests/           导出、部署和压测防护的单测与端到端测试、只读冒烟检查及部署门禁
```

## 安全模型

- 平台**永不执行**技能包内容：只做托管与分发，运行安全由使用方 agent 的沙箱承担；
- 上传校验：zip-slip/路径穿越/软链拒绝、20MB 上限、隐藏与垃圾条目剥离、可执行类文件告警标记；
- 凭据只经环境变量注入：管理员唯一来源是 `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD`（或权限 600 的 `admin.env`），口令不落仓库、镜像、备份与日志；
- 口令 Argon2id 哈希存储；PAT 仅存 SHA-256；会话使用 HttpOnly Cookie；登录接口限流；
- git 网关只读，`hub.git` 全库只含公开技能；私有内容对匿名与无权用户不可见；
- 方式一对外开放 HTTPS 端口，方式二只将容器端口绑定到宿主机回环地址，由宿主机 nginx 提供 HTTPS。

## 贡献

欢迎 Issue 与 PR：开发环境、测试要求（每个功能须有单元与 e2e 测试、全绿才能合并）、提交信息风格见 [CONTRIBUTING.md](CONTRIBUTING.md)。安全问题请不要开公开 Issue，走 [SECURITY.md](SECURITY.md) 的私密披露渠道。社区行为准则见 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。

## 许可证

本项目以 [MIT License](LICENSE) 发布，Copyright (c) 2026-2027 dayinliu。
