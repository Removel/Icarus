# A 版 UI 基线与接口联调起点

2026-12-16 · 以当前页面作为联调前的回归参照。下一步先接统一记忆，不再以调整布局为主。**页面可操作不代表数据已持久化，也不代表 Agent 已使用新记忆。**

[原需求与 W 编号](plan.md) · [现有接口映射](../../api-map.md) · [飞书实施与联调记录](https://my.feishu.cn/docx/PFs5djtjzoicBjxoTZqcp6Tinwg)

本页记录联调前的快照。迁移后的「记忆」默认进入 `#/memories/service`，「观测与交互」从统一后端读取动态和服务状态。快照中的样例页面与对应测试已移除。当前接入范围见 [WebUI 接口映射](../../api-map.md)。

## 接口切换前的实际行为

| 入口 | 现在的数据来源 | 接入时保留或明确区分的行为 |
| --- | --- | --- |
| 会话 `#/chat` | 现有 Agent Gateway 的 `/rpc` 和 `/resources`，不是统一后端 | 保留新建、历史、订阅、发送、流式消息和图片。主题预览、评价只是页面状态，不改变 Agent 召回。 |
| 记忆 `#/memories/all` | `useSampleMemories()` 本地样例，刷新后重置 | 保留筛选、详情深链接、返回位置、草稿保护。新增、编辑、归档和恢复目前仅修改样例；图谱连线表示共享样例主题，不代表服务端关系。 |
| 观测与交互 `#/activity/feed` | 样例动态与动作预览 | 预览不触发真实动作。全局面板内的统一登录、设备配对和扩展安装仍未接入。 |
| 账户 → 旧版资料 | `#/memory/all`、`#/knowledge/sources`、`#/people` 分别使用 Mem0、OpenKB、rela-mem | 仅作兼容入口。新记忆路由用复数 `memories`，请求失败不得自动切回单数 `memory` 或样例。 |

独立 Shell 保持三个平级工作区。以 390、768、1280 px 检查导航、滚动和横向溢出，窄屏检查底栏、输入区和详情抽屉。深浅色下都要能区分页标题、条目标题、摘要与辅助信息；切换会话不改变记忆页样式。联调允许为真实数据补充加载、空态、错误、长文本和权限提示。

## 下一步与验收证据

1. **W01：先打通访问链路。** 确认隔离测试地址、Access 登录方式、Proxy 转发路径及用户数据范围。Vite 和 Node 采用一致的同源入口，服务密钥不进入浏览器。两种入口都要覆盖成功、未登录、网络错误、非 2xx、HTTP 200 但业务 `code !== 0`；过期响应不得覆盖当前筛选结果。
2. **W02–W03：先读后写。** 按服务契约用 `GET /api/domain/memories` 分页、`POST /api/app/memories/batch-get` 取本页详情、`POST /api/app/memories/search` 做关键词搜索。区分空列表、请求失败与详情不存在，搜索只展示 top-k。先确认人物、事物与实体字段的映射，不能直接把 UI 分类当作接口枚举。用授权服务返回的同一 ID 对照列表、详情和刷新结果，才记录为真实读取通过。
3. **W04–W05：再验证持久化。** 只在授权隔离环境新增、修改、归档、恢复，每步刷新并按同一 ID 回读。提交结果未知或部分成功时保留草稿和已知 ID，先核对，不自动重试创建。Agent 召回、数据迁移、旧服务下线分别验收。

以上为待办，不是联调结果。后续在飞书按“离线回归 / 真实读取 / 持久化 / Agent 联调”分别登记环境、版本、操作和结果，不记录凭据或真实用户内容。

## 如何复核这版 UI

- WebUI：`feat/webui`，Git 底座 `ab0c2ddfffd8cffc2547039f40bdf7edd33b8abf`（核对时等于 `upstream/feature`）。**A 版还在未提交工作树，单独检出该提交无法复现。**
- 本地快照：`apps/webui/test-results/baselines/ui-a-2026-12-16.zip`（已忽略，未上传）。在上述底座的独立副本中，将压缩包内 `webui/` 的内容覆盖到 `apps/webui/`；共 37 个源码、包配置和测试文件。`reference/` 是 13 张既有视觉参考图，`manifest.json` 记录逐文件 SHA-256。不要覆盖正在开发的工作树。
- 快照 SHA-256：`8b17444553e57f04b3ba8bbd008f8b6f84b87b94a7cb07499dda07f237ab3704`。
- 后端契约：独立工作树 `Icarus-backend` 的 `upstream/feat/backend` 对照版本 `f7d08d1`，含 `feat/icarus-mem` 的 `aa62d20`。核对该树中 `apps/backend/API.md`、`apps/icarus-mem/docs/API.md`。未合并到 WebUI，也未据此确认服务部署。

在 `apps/webui/` 下执行离线回归（PowerShell，使用模拟服务）：

```powershell
$env:WEBUI_BROWSER_CHANNEL = 'msedge'
python scripts/test.py -v --tb=short test/apps/shell/test_workbench.py test/apps/shell/test_chat_shell.py test/packages/memory_app/test_unified.py test/packages/chat_app/test_refinements.py
```

2026-12-16 复测：以上四个文件共 39 项通过（79.83 秒），不含真实服务或模型调用。
