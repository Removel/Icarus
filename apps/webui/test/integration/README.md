# 真实服务验收

测试通过生产 Node 入口访问真实 Service Manage、Event、icarus-mem、Agent。先构建 WebUI 并配置后端。测试从根 `.env` 和进程环境读取凭据，进程环境优先。

在 `apps/webui` 使用 PowerShell：

```powershell
pnpm build
$env:WEBUI_BROWSER_CHANNEL = 'msedge' # 已安装 Chromium 时可不设置
$env:WEBUI_LIVE_TESTS = '1'
pnpm test test/integration/test_live.py::test_real_unified_reads_and_agent_rpc -q
```

此用例验证本地登录、真实读取以及 Agent WebSocket RPC。运行其他用例时，可按需启用模型调用：

```powershell
$env:WEBUI_LIVE_MODEL = '1'
pnpm test test/integration -q
```

- `WEBUI_LIVE_MODEL` 覆盖 Agent 文本回复、刷新历史、WebSocket 断线恢复、引导和取消。
- 不提供 `WEBUI_LIVE_URL` 时，测试自行启动临时端口上的生产 Node 入口并生成临时 Basic 凭据。
- 提供 `WEBUI_LIVE_URL` 与 `WEBUI_LIVE_PASSWORD` 时，使用已有入口，Basic 用户名须为 `live-test`。统一服务用例还需配置该入口的本地 WebUI 账号。

Agent 使用 pytest 临时工作区。模型测试应在独立验收环境运行。

测试结束后清除本终端的 `WEBUI_LIVE_*` 环境变量，可恢复普通回归。CI 默认跳过真实服务测试，不能将 skipped 记录算作模型验收。
