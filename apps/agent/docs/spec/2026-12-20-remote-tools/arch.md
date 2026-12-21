# Agent 远程工具

`remote-tools` 是一个 Session 级 Plugin。它给模型提供三个固定入口，远程服务上报的能力不注册到 `ToolRegistry`，也不写入 System Prompt。它与 MCPPlugin 相互独立。

## 发现和执行

1. `remote_tool_list(service?, page=1, page_size=20)` 获取当前在线工具的名称、描述和 `tool_ref`。按服务名、工具名排序，以工具为单位分页，按服务分组返回。
2. `remote_tool_search(query, service?, limit=5)` 按工具名、描述和服务名搜索，返回匹配工具的完整 `parameters` JSON Schema。可选 `service` 精确匹配服务名。两个入口都实时请求 `GET /tools`，不在会话启动时联网。
3. `remote_tool_execute(tool_ref, arguments={})` 将会话内发现的引用还原为 `service_id` 和工具名。同步和异步执行都由 `ToolExecutor` 传入原始 `tool_call_id`，模型不能指定目标地址、调用身份或调用 ID。执行默认串行，不自动重试。

每次成功发现都按后端完整目录更新当前会话的引用。服务 ID 和工具名相同时引用保持稳定；同名服务重新注册不会接管旧引用。服务离线或工具撤销后需重新发现。会话卸载后引用不保留。

## 连接与结果

[Agent 入口](../../../src/agent_app/transport/main.py) 用已有的 `ICARUS_SERVICES_URL` 和 `ICARUS_AGENT_SERVICE_KEY` 构建客户端，复用应用生命周期内的 HTTP 连接。独立运行时若没有客户端，工具返回未配置错误，不阻塞会话。插件不按任务来源增加执行限制。

[Service Manage](../../../../backend/API.md#agent-远程工具) 验证调用方身份、目标服务当前状态和工具参数，并用目标服务的 `agent_key` 转发。插件只接收工具结果，`success=false` 与传输失败分别处理。执行超时、响应缺失或连接中断时结果可能未知，不应自动重发。`runtime.plugin_config.remote-tools.timeout_seconds` 默认 32 秒，单次请求也受工具执行预算约束。

[插件实现](../../../src/agent_app/plugins/remote_tools/) · [会话与 HTTP 契约测试](../../../test/agent_app/plugins/remote_tools/test_plugin.py)
