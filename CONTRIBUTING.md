# 贡献指南

感谢关注 skill-hub！提交 Issue 或 Pull Request 之前，请先阅读本指南。社区行为准则见 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。

## 开发环境

| 依赖 | 版本 | 用途 |
|---|---|---|
| Go | 1.26+（CI 使用 1.27.x） | `server/` 后端 |
| Node | 24（与 CI 一致） | `web/` 前端（Vite/Vitest/Playwright） |
| Python | ≥ 3.8 | `cli/` 与 `tests/`（CLI 测试需 `pytest`） |
| Docker + compose 插件 | 稳定版 | 隔离部署验收（`tests/admin_gate.py deploy`） |
| git | 任意近期版本 | — |

```bash
# 后端
cd server && go run .          # :8080，数据目录 ./data
# 前端
cd web && npm run dev          # :5173，/api /git 代理到 8080
```

Playwright chromium 首次安装受限网络可走镜像：
`$env:PLAYWRIGHT_DOWNLOAD_HOST='https://cdn.npmmirror.com/binaries/playwright'; npx playwright install chromium`。

## 测试要求（不可协商）

- **每个功能必须同时具备单元测试与 e2e 测试**，没有测试的功能视为未完成；
- 从仓库根目录分别运行 `cd server && go test ./...`、`cd web && npm run test:unit`、`cd web && npm run test:e2e`、`cd cli && python -m pytest` 和 `python -m unittest discover -s tests -p 'test_*.py'`。全部通过后才能合并。
- **修复 bug 先写失败回归测试**，再修复，测试转绿后提交；
- 推荐实现者与测试者分离（实现者不为自己写的代码补测试），详见 [AGENTS.md](AGENTS.md) 与 [docs/testing-policy.md](docs/testing-policy.md)。

## 提交信息风格

沿用仓库现有惯例（Conventional Commits 变体）：

```
feat(auth): enforce single env-configured bootstrap admin
fix: 修复回滚后版本号显示错误
test: verify deployment and anonymous access policies
docs: 更新测试策略
cd: 调整部署流水线
```

- 格式：`<type>(<scope>?): <subject>`，常用 type：`feat` / `fix` / `test` / `docs` / `refactor` / `cd`；
- 主题可用中文或英文，一行说清改动。

## PR 流程

1. Fork 或从 `main` 切出功能分支；
2. 实现功能（此时不含测试）；
3. 补齐单元测试与 e2e 测试（推荐由未参与实现的人补写）；
4. 本地跑全部测试命令并确认全绿；
5. 提交 Pull Request，按模板勾选检查清单。

### 检查清单

- [ ] 已补充单元测试与 e2e 测试（或说明为何不需要）
- [ ] `cd server && go test ./...` 全绿
- [ ] `cd web && npm run test:unit` 全绿
- [ ] `cd web && npm run test:e2e` 全绿
- [ ] 修复类变更附带了失败回归测试（先红后绿）
- [ ] 提交信息符合 `<type>(<scope>): <subject>` 风格
- [ ] 代码、测试、文档中不含真实口令、令牌、内网地址、IP 或本机绝对路径
- [ ] 行为或接口变更同步更新了 README / docs

## 安全问题

请不要以公开 Issue、PR 或讨论的形式报告安全漏洞，走 [SECURITY.md](SECURITY.md) 中的私密披露渠道。
