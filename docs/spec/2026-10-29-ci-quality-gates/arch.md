# CI 质量门禁

仓库只保留两个工作流：[ci.yml](../../../.github/workflows/ci.yml) 负责调度和汇总，[webui.yml](../../../.github/workflows/webui.yml) 负责独立的浏览器分片和报告。自研应用由 [CLI](../../../cli/build.sh) 组装为单机分发包，Docker Compose 只运行[外部中间件](../../../cli/compose.yaml)。CI 不构建或推送应用镜像，不定时执行回归，不自动发包。

## 何时检查

`ci.yml` 监听目标为 `feature`、`dev`、`main` 的 PR、这些分支的 push 及手动运行。没有 workflow 级路径过滤。重复运行按 PR 编号或 ref 取消旧任务。`webui.yml` 只接受 `workflow_call` 和手动运行。

`changes` 取完整 Git 历史，由 [changes.py](../../../scripts/ci/changes.py) 计算影响范围。PR 比较 base 和 head 的 merge-base 到 head，检查的是 GitHub 的测试合并提交；push 比较 before 和 after。重命名保留新旧两条路径。手动运行、新分支、无法取得基线、共享输入和未知路径均执行全量检查。

| 变更路径 | 除 `syntax` 外选中的任务 |
| --- | --- |
| `docs/**`、根 `README.md`、`CONTRIBUTING.md`、`AGENTS.md`、`LICENSE` | 无；应用源码中的 Markdown、JSON 仍按应用处理 |
| `apps/agent/**` | `agent`、`tui`、`webui` |
| `apps/backend/**`、`apps/icarus-mem/**` | `agent` 和对应 Go 测试目标 |
| `apps/tui/**`、`apps/webui/**` | 各自对应的 `tui` 或 `webui` |
| `sdk/go/**`、`templates/service-go/**`、`templates/go.work`、`templates/go.work.sum` | Go 的 `sdk` 目标，同时测试 SDK 与服务模板 |
| 其他（含 CLI、共享协议、Makefile、CI 配置） | 全部，含 `repository-control` 和三个 Go 目标 |

多路径取并集。选择器输出 `expected` 供任务条件和最终门禁共同使用；`go_targets` 只列出需要运行的 Go 矩阵项，无目标时不运行 `go`。

## 检查任务

`syntax` 总是执行 actionlint 及 [checks.py](../../../scripts/ci/checks.py) 的 Python 编译、逐文件 Shell 语法、事件对应的 Git 差异空白检查。通过后，选中的任务在独立 runner 并行执行：

- `repository-control`：借用 Agent 的私有 Python 环境运行 `make test-cli`，覆盖 `cli/test` 和 `scripts/tests`。
- `agent`：Linux 用 `venv` 和 `pip` 跑 `make test-agent`、`make typecheck-agent` 和 `make check-package-agent`。只有 Windows 通过 `uv run` 跑应用自有的契约测试并启用 uv 缓存，避免 Linux 在成功后尝试保存不存在的缓存目录。
- `tui`：安装应用自己的开发依赖并运行 `make test-tui`。
- `go`：矩阵调用 `make test-backend`、`make test-icarus-mem`、`make test-sdk`。SDK 测试禁用工作区，模板测试通过 [go.work](../../../templates/go.work) 使用本地 SDK；两者都不是已发布版本的外部安装验证。
- `webui`：首个分片执行静态检查、构建和生产入口验证，四个分片独立运行浏览器测试。汇总要求所有分片成功且每个收集项恰好执行一次。详见 [WebUI 测试架构](../../../apps/webui/docs/spec/2026-10-29-test-performance/arch.md)。

## 结果与权限

`ci-required` 通过 `always()` 等待全部依赖，由 [check_results.py](../../../scripts/ci/check_results.py) 验证变更检测和每个预期任务均为 `success`。预期任务缺失、跳过、失败或取消均不通过；未选中的任务允许跳过。CI 摘要记录比较范围、选择理由和任务结果。Python 和 WebUI 测试报告保留 14 天。

普通 CI 使用 `contents: read`，checkout 不保留凭据，不使用发布密钥。外部 Actions 固定完整 SHA。[Dependabot](../../../.github/dependabot.yml) 的依赖更新检查与定时测试无关。分支保护和必需检查是独立的 GitHub 仓库设置。
