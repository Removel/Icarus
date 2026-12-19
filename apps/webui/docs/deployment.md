# 单用户部署与运维

WebUI 的 Node 入口提供静态资源、同源代理和单用户 Basic 认证。后端仍独立部署，浏览器入口认证不构成后端多租户隔离。统一后端的本地账号需要回环部署。

## 单机分发（推荐）

在分发包根目录填写 `.env` 中的模型和本地账号，执行 `./icarus init`、`./icarus start`，然后在浏览器打开命令输出的地址，在「账户 → 登录」登录。默认端口 8080。无需在此应用下另建 `.env.local`。CLI 统一注册服务并注入下表中的内部参数。状态检查：`./icarus status`，日志：`./icarus logs webui`。

对外访问时让同机 HTTPS 反向代理转发至回环地址，保留 Host、Origin 和 WebSocket 升级头，在根 `icarus.toml` 的 `[webui]` 下显式设置 `origin = "https://your-domain.example"`。不要对外开放数据库、Agent 或内部 RPC。

## 独立开发

在 `apps/webui` 中使用 Node.js 22.12+、pnpm 10.32.1：

```sh
pnpm install --frozen-lockfile
pnpm build
```

将 `.env.example` 复制为 `.env.local`，填写后端地址及凭据，然后启动：

```sh
node --env-file=.env.local server/index.mjs
```

默认打开 `http://127.0.0.1:8080`。`pnpm start` 直接读取进程环境；生产入口不会隐式加载仓库根 `.env`。开发模式 `pnpm dev` 从仓库根目录读取 `ICARUS_` 配置，并监听 `127.0.0.1:5173`。Vite preview 仅用于构建预览，不提供生产认证与代理。

构建会为超过 1 KB 且压缩有效的 JS、CSS、HTML、SVG 生成 `.br` / `.gz` 副本。部署时保留整个 `apps/shell/dist`，Node 入口按 `Accept-Encoding` 协商并返回 `Vary: Accept-Encoding`，不在请求时压缩。没有副本时可回退到原文件。哈希资源继续使用一年 immutable 缓存，HTML 使用 `no-cache`；反向代理应保留这些响应头。

聊天历史会在当前浏览器的 IndexedDB 缓存最多 12 个会话、保留 7 天，刷新后先展示快照，再从服务端重建历史校准。缓存不可用或连续失败时自动停用，不阻塞 RPC；删除会话会清除对应缓存。排查旧快照时可在浏览器开发者工具的 Application / IndexedDB 中删除 `icarus.webui.history`，无需修改后端数据。性能实现与验证见 [WebUI 性能改造](spec/2026-10-24-webui-performance/plan.md)。

## 配置

开发使用 `127.0.0.1:5173`，Node 运行默认使用 `127.0.0.1:8080`。浏览器通过这个入口发起所有请求。新版后端独立启动，Service Manage 和 Event 的默认 HTTP 端口是 18090 和 18092。Agent 通常注册在 8765，记忆服务通常注册在 8081，两者的实际地址由 Service Manage 管理。

图片请求走同源 `/api/unified/agent/resources`。反向代理的请求体上限应允许单张 20 MiB 原始图片，代理保留 Agent 的二进制上传和下载。

| 变量 | 默认值或用途 |
| --- | --- |
| `ICARUS_WEBUI_HOST` | `127.0.0.1`；非回环地址必须设置入口账号密码 |
| `ICARUS_WEBUI_PORT` | `8080` |
| `ICARUS_WEBUI_ORIGIN` | 浏览器实际访问的完整 origin，例如 `https://icarus.example.com`；用于校验写入和 WebSocket，不含路径 |
| `ICARUS_WEBUI_USER` / `ICARUS_WEBUI_PASSWORD` | 配对设置的入口 Basic 账号密码；用户名不可含冒号 |
| `ICARUS_SERVICE_MANAGER_ENDPOINT` | 新版 Service Manage，例如 `http://127.0.0.1:18090` |
| `ICARUS_SERVICE_USER_KEY` | 后端初始化生成的 WebUI `USER_KEY` |
| `ICARUS_EVENT_ENDPOINT` | 聊天发送必需的 Event 服务，例如 `http://127.0.0.1:18092`；未配置时不会退回直接 RPC 提交 |
| `ICARUS_AGENT_WORKSPACE` | Agent 主机上已解析的绝对路径，与 Agent 启动配置一致，登录后自动打开。聊天只能投递到该 Agent 接受的工作区。 |
| `ICARUS_AGENT_TARGET` / `ICARUS_MEMORY_TARGET` | 已注册的服务名，通常为 `agent` 和 `mem` |
| `ICARUS_LOCAL_LOGIN_USERNAME` / `ICARUS_LOCAL_LOGIN_PASSWORD` | WebUI 本地账号，密码至少 16 字符，与服务 Key 分开 |
| `ICARUS_MEMORY_WRITE` / `ICARUS_MEMORY_KNOWLEDGE_WRITE` | 设为 `1` 启用写入／知识文件写入，先配置好 icarus-mem 对应存储和 embedding |

后端地址不支持路径前缀或内嵌用户名密码。服务凭据只存在于 Node 进程，入口的 Authorization、Cookie 和客户端伪造的服务凭据不会转发到后端。健康检查 `GET /health` 无需认证，只表示 WebUI 进程存活，不代表后端可用。

通过单机 CLI 启动时，Node 只接收本服务需要的参数，不直接读取根 `.env`。改动登录配置后运行 `./icarus restart webui`；端口变化需要 `stop`、`init`、`start`。打开「账户 → 登录」后即可使用新版接口。

服务或记忆写入超时后，可刷新对应记录核对结果再提交。服务注册、首次开通调用权限和重置凭据时，新签发的凭据只在当前操作结果中显示一次。重置会立即使对应旧凭据失效。若重置了 WebUI 正在使用的用户凭据，请更新 `ICARUS_SERVICE_USER_KEY` 并重启 WebUI。

非本机部署应由 HTTPS 反向代理终止 TLS，保留浏览器的 `Host`、`Authorization`、`Origin` 以及 WebSocket 的 `Upgrade`、`Connection` 请求头。将 `ICARUS_WEBUI_ORIGIN` 配置为外部 HTTPS origin，并将 WebSocket 空闲超时设置为适合长对话的值。入口校验 Host，不信任 `X-Forwarded-*` 来决定允许来源。所有非 GET/HEAD API 请求及 WebSocket 都需匹配配置的 Origin；命令行验证写入时同样需要发送该请求头。

## 容器

构建上下文为 `apps/webui`：

```sh
docker build -t icarus-webui:local .
docker run --rm --env-file .env.local -e ICARUS_WEBUI_HOST=0.0.0.0 -p 127.0.0.1:8080:8080 icarus-webui:local
```

容器以非 root 用户运行。上面的端口映射示例适用于静态入口，需要入口账号密码。统一后端接入使用本机回环模式。容器内的 `127.0.0.1` 指向容器自身。镜像包含构建产物与 Node 入口，凭据通过进程环境注入。

## 验收

```sh
node --env-file=.env.local server/check-services.mjs
```

该命令读取注册服务、Event 列表、记忆列表和 Agent 心跳。各项分别输出状态，命令不打印数据和凭据，也不调用模型。浏览器联调还应通过已登录页面验证 Agent WebSocket 和 `runtime.get_status`。

## 升级和回滚

记录当前镜像标签或保留上一版 `apps/shell/dist` 和 `server`，固定锁文件安装并运行检查后构建新版本。完成后端备份后，在测试入口验证配置与关键流程，再切换服务并检查 `/health` 和真实服务检查命令。回滚时恢复上一版镜像或成对恢复静态产物与 Node 入口，保留外部环境配置。WebUI 不执行后端数据迁移；已发生的业务写入需遵循相应后端的恢复流程。

## 排障

| 现象 | 检查 |
| --- | --- |
| 启动拒绝非回环监听 | 配对设置入口用户与密码 |
| 页面 401 | 核对入口 Basic 凭据；浏览器可能缓存旧凭据 |
| 写入或对话 403 | 核对 `ICARUS_WEBUI_ORIGIN` 与地址栏 origin、反向代理是否保留 Host 和 Origin |
| API 502 | 检查后端进程、容器网络地址和端口；运行真实服务检查 |
| 图片接口不可用 | 检查 Agent 注册状态和 `/api/unified/agent/resources` 代理 |
| 图片上传 413 | 单张限制 20 MiB，同时检查外层反向代理请求体限制 |
| 记忆 401/403/503 | 核对 WebUI 本地登录、服务注册权限和记忆心跳 |
| 对话断线 | 检查 Agent 心跳和同源 `/api/unified/agent/rpc` 的 WebSocket 升级 |
| 指令提交结果未知 | 在「动态」核对是否已收到后再重试 |
| 语义检索或记忆内容写入失败 | 检查 icarus-mem 的 embedding 地址、模型和凭据 |

## 真实服务验收与配置核对

自动化验收见[测试说明](../test/integration/README.md)。真实服务测试应使用隔离主题和临时会话工作区。
