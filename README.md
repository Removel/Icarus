<h1 align="center">
  <img src="apps/webui/apps/shell/public/icarus-logo.svg" width="320" alt="Icarus">
</h1>

<p align="center"><strong>让agent主动联系和记忆这个世界</strong></p>

<p align="center">
  <a href="apps/agent/"><img alt="Python 3.11+" src="https://img.shields.io/badge/Python-3.11%2B-3776AB?logo=python&amp;logoColor=white"></a>
  <a href="apps/backend/"><img alt="Go 1.27.4" src="https://img.shields.io/badge/Go-1.27.4-007D9C?logo=go&amp;logoColor=white"></a>
  <a href="apps/webui/"><img alt="TypeScript 5.9" src="https://img.shields.io/badge/TypeScript-5.9-3178C6?logo=typescript&amp;logoColor=white"></a>
  <a href="apps/webui/server/"><img alt="Node.js 22.12+" src="https://img.shields.io/badge/Node.js-22.12%2B-417E38?logo=nodedotjs&amp;logoColor=white"></a>
</p>

<p align="center">
  <code>FastAPI</code> <code>go-zero</code> <code>Gin</code> <code>GORM</code> <code>gRPC</code> <code>React 19</code> <code>Vite</code> <code>Textual</code>
  <br>
  <code>PostgreSQL + pgvector</code> <code>FalkorDB</code> <code>Redis</code> <code>NATS JetStream</code> <code>Docker Compose</code>
</p>

<p align="center">
  <a href="docs/assets/icarus-demo.mp4?raw=true">
    <img src="docs/assets/icarus-demo.webp" width="100%" alt="Icarus WebUI 操作演示：从主题图谱打开并编辑提交清单，在同一主题的新会话中提问，再查看消息的处理结果">
  </a>
  <br>
  <a href="docs/assets/icarus-demo.mp4?raw=true"></a>
</p>

<p align="center">
  <a href="#三大特性">三大特性</a> ·
  <a href="#安装方式">安装方式</a> ·
  <a href="#cli-配置与运行">CLI 配置与运行</a> ·
  <a href="#接入自定义服务">接入自定义服务</a> ·
  <a href="CONTRIBUTING.md">贡献指南</a>
</p>

**Icarus 是一个可以自托管的长期个人智能体。** 
模型可以换代，而 Icarus 让你不必每次都向一个更聪明的陌生人重新介绍自己。

## 三大特性

Icarus和其他的agent有什么不同？如下所示：

### 01 · 可自由扩展的插件系统

在 Icarus 里，记忆、人格、联网检索，甚至 Agent 自身的推理与执行，都是[插件](apps/agent/src/agent_app/plugins/)。
插件可以订阅事件、提供工具、维护自己的状态。你可以为 Icarus 接入新的信息源和行动能力，也可以复用已有的 MCP 工具，无需改动推理核心。

### 02 · 覆盖人、事、物与知识的可视化图记忆

Icarus 把人物、事物、属性、事件、规则和知识文档连成一张[记忆图谱](apps/icarus-mem/)。
你可以按关键词或语义检索，在 WebUI 的主题画布上沿着连线探索关系，点开节点阅读原文、编辑知识，也可以让 Agent 追溯一条规则如何演变。
同一主题下的新会话能召回这些记忆，接着上次的结论往下走。

### 03 · 多 Agent 按主题协作，主动观测与交互

一次协作可以始于你的一句话，也可以始于某个应用或设备上报的事件。
Icarus 根据事件内容和已有任务判断是否需要行动，把相关工作归入同一主题。多个 Agent 在独立会话中并行处理任务，
共享主题记忆、交换结论。有依赖的任务会等待前置工作完成。你可以在「观测与交互」里查看事件从投递到处理的全过程。

## 安装方式

当前面向 **Linux 单机、单用户部署**。运行需要 Python 3.11+（含 `venv`）、Node.js 22.12+、Git 和 Docker Compose v2。
对话模型与 Embedding 服务由你自行提供。

### 从源码安装

另需 Bash、Go 1.27.4+ 和 pnpm 10.32.1（或 Corepack）。以下命令获取当前开发版：

```bash
git clone --branch feature https://github.com/Removel/Icarus.git
cd Icarus
cp -n .example.env .env
```

填好配置后执行下节的 `./icarus init`。首次安装时，如果没有 `runtime/`，CLI 会自动构建。

### 使用分发包安装

在构建机的仓库根目录执行 `make build`，将生成的 `dist/icarus-*.tar.gz` 解压到目标机器的**空目录**。
进入解压目录，直接填写包内的 `.env`。目标机器无需安装 Go 和 pnpm，但 CPU 架构及 Python 次版本须与构建机一致。

## CLI 配置与运行

以下命令均在 `icarus` 所在目录执行。CLI 在宿主机上运行 Backend、icarus-mem、Agent 和 WebUI，[Docker Compose](cli/compose.yaml) 只管理中间件。

### 配置

CLI 从同目录的 [`.env`](.example.env) 读取登录信息和模型配置：

| 用途 | 配置项 | 填写说明 |
| --- | --- | --- |
| WebUI 登录 | `USERNAME`、`PASSWORD` | 密码至少 16 个字符 |
| 对话模型 | `LLM_PROTOCOL`、`LLM_BASE_URL`、`LLM_MODEL`、`LLM_API_KEY` | 协议选 `openai` 或 `anthropic`，填写对应的服务根地址 |
| 记忆向量化 | `EMBEDDING_URL`、`EMBEDDING_MODEL`、`EMBEDDING_API_KEY` | 填写兼容 OpenAI 的**完整接口地址**，例如 `http://127.0.0.1:11434/v1/embeddings`。无需鉴权时可留空密钥 |
| 联网搜索（可选） | `WEB_SEARCH_API_KEY` | 按需单独配置 |

[icarus.toml](icarus.toml) 设置工作区（默认 `~/IcarusWorkspace`）、数据目录（默认 `~/.icarus`）、端口和 WebUI 访问地址。
使用远程接口时，对话模型会收到本轮所需的上下文，向量服务会收到用于生成向量的文本。

### 初始化与启动

```bash
./icarus init     # 准备依赖和中间件，初始化数据库，注册服务并生成凭据
./icarus start    # 按依赖顺序启动核心服务和 WebUI
./icarus status   # 检查进程、中间件和服务连接
```

打开 **<http://127.0.0.1:8080>**，用 `.env` 中的账号登录。在「记忆」里新建主题，回到会话输入框选择该主题，即可让多段对话共用主题记忆。

### 日常使用

| 命令 | 用途 |
| --- | --- |
| `./icarus start` | 启动已初始化的服务，日常启动无需重复初始化 |
| `./icarus status` | 查看整套服务状态 |
| `./icarus logs agent` | 持续查看 Agent 日志，加 `--no-follow` 只看最近记录 |
| `./icarus restart webui` | 单独重启 WebUI，也可指定 `backend`、`mem` 或 `agent` |
| `./icarus stop` | 停止应用和中间件，保留数据 |
| `./icarus tui` | 连接本机 Agent。仅源码版提供，首次使用前执行 `make install-tui` |

更换版本或修改端口前先执行 `./icarus stop`，完成后重新执行 `init` 和 `start`。
升级时保留 `.env`、`icarus.toml` 和完整数据目录，包括 `secrets.json`。

## 接入自定义服务

用仓库里的 [Go SDK](sdk/go/service/) 和 [服务模板](templates/service-go/) 就能把自己的应用或设备接入 Icarus。
服务独立运行，既可以主动上报观测事件，也可以向 Agent 提供工具，或向用户开放受保护的 HTTP 接口。
SDK 负责鉴权、心跳和请求分发。

### 1. 注册服务

在 WebUI 打开 **观测与交互 → 添加连接**。以同机运行的模板为例，服务名填 `clock`，地址填 `http://127.0.0.1:9000`，勾选「允许 Agent 调用」。
注册后保存为这个服务签发的凭据。每个部署实例单独注册。

### 2. 运行模板

需要 Go 1.23+。从源码仓库根目录进入模板，[Go 工作区](templates/go.work) 会直接引用本地 SDK：

```bash
cd templates/service-go
cp -n config.example.yaml config.yaml
cp -n .env.example .env
```

将刚签发的凭据填入**模板目录的 `.env`**。监听地址和 Backend 地址在 `config.yaml` 中设置，同机默认部署无需修改。

| 模板配置项 | 用途 | 自定义入口 |
| --- | --- | --- |
| `ICARUS_SERVICE_KEY` | 必填，用于心跳、下线和上报事件 | [events/report.go](templates/service-go/events/report.go) · `app.ReportEvent` |
| `ICARUS_AGENT_KEY` | 启用 Agent 工具，模板提供 `get_time` | [tools/time.go](templates/service-go/tools/time.go) · `app.RegisterTool` |
| `ICARUS_USER_KEY` | 勾选「允许用户调用」后可启用 `GET /api/status` | [handlers/status.go](templates/service-go/handlers/status.go) · `app.HandleUser` |

```bash
go build -o my-service .
./my-service -f config.yaml
```

在「观测与交互 → 服务状态」确认 `clock` 在线后，试着让 Agent 调用 `clock` 的 `get_time` 查询 `Asia/Shanghai` 的当前时间。

### 3. 换成自己的业务

在 `tools/time.go` 中用自己的输入结构体和业务函数替换 `TimeInput`、`GetTime`，再用 `service.Tool` 声明工具名称和说明。
如果只需上报事件，填好 `ICARUS_SERVICE_KEY` 即可。在另一个终端进入同一模板目录，发送一条测试事件：

```bash
./my-service -report '机房温度超过 30°C，请检查散热情况。'
```

命令返回事件 ID 后退出。在「观测与交互 → 动态」查看投递状态和处理结果。
将模板复制到独立仓库或给现有 Go 服务接入 SDK，见[扩展服务开发指南](templates/service-go/usage.md)。
