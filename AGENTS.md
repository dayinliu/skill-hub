# skill-hub 仓库协作约定（面向 AI agent 会话）

## 测试纪律（最高优先级）

1. **每个功能必须同时具备单元测试和 e2e 测试**（策略见 [docs/testing-policy.md](docs/testing-policy.md)）。
2. **测试由独立 agent 编写**：实现功能的 agent 不给自己写的代码写测试。功能实现完成后，Lead 必须派出专门的 test agent（命名建议 `go-tester` / `web-tester`）补齐：
   - Go 后端：`cd server && go test ./...`（单测 + httptest 集成）
   - 前端：`cd web && npm run test:unit`（Vitest）与 `npm run test:e2e`（Playwright）
3. **测试全绿是提交前置条件**；修复 bug 先写失败回归测试再修复。

## 运行命令速查

```bash
# Go 后端测试（单测 + API 集成/e2e）
cd server && go test ./...

# 前端单元测试
cd web && npm run test:unit

# 前端 e2e（自动拉起 Go 后端 + vite dev，需本机有 go/node/git）
cd web && npm run test:e2e
```
