# Icarus 单机 CLI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 解压分发包，只编辑 `.env`，运行 `./icarus init` 和 `./icarus start` 就能登录、聊天、使用记忆及管理外部服务。

**Architecture:** 用固定的本机进程和一份 Compose 替代通用 TOML 注册表。应用只读取自己的参数，CLI 不懂模型协议、消息语义或服务凭据的签发算法。与保留旧控制面相比，舍弃任意远程编排；与全容器方案相比，保留 Agent 对宿主工作区的访问。

**Tech Stack:** Linux、Python 3.11+ 标准库、Docker Compose v2、Node 22.12+；构建机另备 Go、Corepack 和 Agent wheel 构建环境。

**Spec:** [本页 · 部署约定](#部署约定)（2026-12-19 确认的分发流程）。

## Global Constraints

- 分发时不含本机凭据、数据、源码 checkout 或虚拟环境。只有 `.env` 必填；可选 `icarus.toml` 统一端口、数据目录和工作区。
- 仅管理自有进程和容器；不得自动切换存量数据库、重签凭据或清空卷。外部模型和扩展服务不随 CLI 启停。
- 不提交 Git；不改 README。按 f787ffd 的部署范围统计，去空行和整行注释，目标 ≤ 1305 行（基线 2610），新增部署逻辑、模板和构建脚本计入，测试不计。

## Review Focus

- 端口覆盖后 RPC、HTTP、服务注册与 WebUI 仍一致。
- 初始化中断、重跑或缺失凭据不覆盖既有用户资产。
- PID 复用或端口被他人占用不应误认或误停。
- 密钥不泄露给无关子进程、构建包、日志或浏览器。
- 在源码目录外、无 Go 和 pnpm 的运行环境能用同一份分发包启动。

---

## 部署约定

默认回环监听。单 PostgreSQL 17 容器，`icarus_backend` 与 `icarus_mem` 分库分账号，只有后者启用 vector；另有 Redis、JetStream 和 FalkorDB。init 负责检查、按需准备依赖和镜像、创建私有目录、启动 PostgreSQL、增量迁移、由 Backend 注册 webui/agent/mem 并同步地址。start 只复用本地资源，按依赖启动四个 Backend 进程、Memory、Agent、WebUI。TUI 独立；不自动迁移旧多实例数据库。

### Task 1: 固定入口和配置

**Files:** `icarus`, `cli/{main,config}.py`, `.example.env`, `icarus.toml`, `cli/test/{test_main,test_config}.py`。
- [x] 先测 `assert cfg.ports['postgres'] == 15432`、同一端口冲突拒绝、不同 cwd 使用入口路径、密码不因 # 或 $ 改写。用 Agent 环境运行 `python -m pytest cli/test`，确认新模块还不存在。
- [x] 实现 `load_config(root: Path)` 和命令分派，按应用生成必要环境，验证重复端口及不输出密钥。重跑以上测试。

### Task 2: 应用接入

**Files:** `apps/backend/services/servicemanage/rpc/cmd/bootstrap/main{,_test}.go`、Backend 四个 `etc/*.yaml` 的启动参数、`apps/icarus-mem/internal/platform/{config/config,embedding/client}{,_test}.go`、`apps/agent/src/agent_app/config/{config_loader,environment}.py` 和镜像路径测试。
- [x] 测试重复注册 `len(rows)==3`、URL 同步而凭据不变、外部 Embedding 的可选 Bearer、Agent 只加载注入的配置。先验证旧代码不满足。
- [x] 复用 Backend 注册事务，提供受保护的凭据输出，明确数据库地址；应用读取自己的连接和模型参数。运行 bootstrap、embedding、Agent config 定向测试后再跑应用套件。

### Task 3: 初始化和进程生命周期

**Files:** `cli/{init.py,runtime.py,compose.yaml}`, `cli/test/test_runtime.py`。
- [x] 先测 `assert old_keys == new_keys`、缺失 secrets 拒绝接管旧库、重复启动 PID 不变、拒绝误停外部进程。确认失败原因。
- [x] 实现 `init(config)`、`start/stop/status/logs(config, service)`，单独重启不连带停库，检查进程归属与就绪、保护存量凭据。重跑 `python -m pytest cli/test`。

### Task 4: 分发和切换

**Files:** `cli/build.sh`、`Makefile`、`scripts/{ci,tests}`、`apps/webui/test/{integration/test_live,test_lifecycle_scripts}.py`、`packages/runtime_environment.py`。旧 `scripts/icarus`、旧应用部署包装、重复 Compose 和对应废弃接口测试退出，用新入口覆盖有效契约。
- [x] 先验证旧构建无法提供独立产物，再打包 Go、Agent wheels 和协议、WebUI、SQL、默认配置；运行 `make build`，在空目录解压检查没有用户文件。
- [x] 真机用独立数据目录执行两次 init、两次 start、status、logs、restart、stop、start；核对两个数据库、注册心跳、WebUI 登录和 WebSocket、对话结果。最后留栈运行。
- [x] 运行受影响套件、编译检查、`git diff --check`，复核部署行数及未通过项。

## 本机验收（2026-12-19）

在 f787ffd 工作区构建 Linux amd64、CPython 3.12 分发包。对照模板核验 `.env`，解压到仓库外，使用独立数据目录。重复初始化保留原凭据和未变更依赖，重复启动复用 PID，单独重启 WebUI 和整栈停启均通过。检查同一个 PostgreSQL 中的两个库、独立 owner、记忆库 vector 0.8.7、三项注册；浏览器登录、Agent WebSocket、向量检索、真实聊天、刷新历史通过，事件终态 `delivered/completed/replied`。复测已存图索引、启动中断和临时注册文件恢复。实机未部署公网代理。

- CLI 与仓库 99 项、Agent 1566 项通过；Backend 15 个、Memory 29 个有测试的 Go 包通过。编译及 `git diff --check` 通过。
- WebUI 全套 329 通过、5 跳过、9 失败。只重跑失败项后剩下 `test_workspace_history.py` 中的最近路径、连接失败、混合非法路径和禁用本地存储四项，原提交隔离复测也全部出现。另五项涉及侧栏、粘贴、空会话、知识文件及实体写入，单独重跑通过。
- TUI 全套 529 通过、6 失败，涉及历史挂载、滚轮、滚动与轮次轨道。两轮重跑分别剩 1 和 2 项，原提交独立运行相同六项有 4 项失败。未修改 TUI 展示逻辑。
- 统计：旧启动器/编排、环境模板、Compose、应用安装与启动包装、Backend YAML 和 bootstrap 等共 37 文件。按非空且非整行 `#`、`//`、`-- ` 统计，原 2610 行，现 1003 行；额外把其他非测试源码、Makefile、CI 等新增行全算入也不超过 1078 行。
