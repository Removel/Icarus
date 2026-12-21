# CI 质量门禁维护计划

目标：让普通 PR 和集成分支 push 只运行受影响的检查，用一个 `ci-required` 汇总结果。保留应用私有环境、并行测试和失败报告，不把测试与外部发布绑定。当前任务与路径映射见 [arch.md](arch.md)。

## 2026-12-21 调整

- [x] 将语法、仓库控制、Agent、TUI 和 Go 任务并入 `ci.yml`，保留独立的 WebUI 分片与报告工作流。删除无人使用的 `skip_control` 输入和重复调度标志。
- [x] 修复 [Agent Linux 作业](https://github.com/Removel/Icarus/actions/runs/50602043834/job/156139233508)使用 pip 安装、却在结束时保存 uv 缓存的问题。保留 Windows 和 WebUI 的 uv 缓存。
- [x] 停止自研应用的镜像构建和发布，移除相应的发布脚本、镜像验证夹具和专属测试。中间件仍由 CLI 的 Compose 管理，不修改运行数据。
- [x] 移除每周回归工作流。普通分支检查和手动全量检查不依赖定时任务。
- [x] 增加 `make test-sdk`，同时纳入本地 `make test` 和 CI 的 Go 矩阵；SDK 与模板独立变更不再触发无关应用。
- [ ] 合入后验证 GitHub 上的真实 PR、push 和手动运行。变更分支保护前另行确认目标仓库和授权。

## 验收

1. 运行 `apps/agent/.venv/bin/python -m pytest scripts/tests/test_ci_*.py -q`、`make test-cli` 和 `make test-backend test-icarus-mem test-sdk`。确认文档、单应用、SDK、混合输入和全量回退的选择集合，失败、取消和漏跑仍阻止通过。
2. 在对应应用环境运行 `make test-agent`、`make typecheck-agent`、`make check-package-agent`、`make test-tui` 和 `make test-webui`。区分既有失败与本次变更，不能通过跳过测试取得绿灯。
3. 执行 `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7`、`python3 scripts/ci/checks.py compile`、`python3 scripts/ci/checks.py shell` 和 `git diff --check`。
4. 远端检查 `changes` 摘要与实际任务、Go 矩阵、测试报告和 `ci-required` 结果是否一致。确认 Linux 不再保存 uv 缓存，普通 CI 不发布任何产物到外部仓库。

[早期实施与验证记录](execution.md)保留当时的应用清单和运行证据，不能视为当前工作流的验收结果。当前 CI 只做验证，不创建版本标签、不上传发行包。
