# Icarus `view_image` 图片链路代码包

导出时间：2026-11-30
状态：**未提交的工作区**（含并行开发改动），不是 release。

## 一、这条链路分五层

```
view_image 工具
  ├─ view_image_tool.py   参数校验、预算判定、并发预留、结果组装
  ├─ image_sources.py     来源读取：workspace 沙箱 / file:// / data: / http(s) / asset
  ├─ image_accounting.py  去重与用量：账本实现 + 扫描历史的兼容实现
  ├─ url_safety.py        协议白名单 / SSRF / 固定 IP / 手动逐跳
  ├─ image_codec.py       唯一的魔数表、防炸弹解码、去 alpha/EXIF、档位编码
  ├─ assets.py            内容寻址落盘 + workspace blobs + 旧布局回退
  ├─ image_ledger.py      SQLite 引用账本（workspace 级、session 作用域）
  ├─ blobs.py             旧 assets → blobs 迁移 + 零引用回收
  └─ image_payload.py     出站编码缓存、超限退役、按轮次降级
```

## 二、关键设计

1. **预算优先**：先定长边与字节（low 768/96KB，high 1568/512KB），再选质量/格式；文字截图颜色少且有锐边时优先 PNG/WebP-lossless。
2. **引用优先**：消息里只存 `assets/<sha>.<ext>`，图片字节永远不进 message plane；provider 需要的 file_id 存在 asset 旁的 sidecar 里，不进历史。
3. **图片生命周期与文本压缩解耦**：本轮 HOT 原样；往前 N 轮 WARM 降到 768/96KB；更旧 COLD 只留确定性占位符。压缩前把所有图片降级为占位符，摘要请求不携带图片字节。
4. **位置判定 fail-open**：找不到 user 轮次边界时不降级、不猜测。
5. **去重按渲染**：`sha256(源) + detail + 格式 + 裁剪区域`；同一渲染在一个 task 内只附着一次，重复调用只回 `already shown`。先看全图再裁局部是新渲染。用 `image_id` 重新打开整图时从账本反查 render_key。`max_bytes` 不参与去重。
   - `region` 坐标基于原图按 EXIF 方向纠正后的 `source_width × source_height`；有 region 时不做 JPEG draft 缩小解码，保证坐标与细节都准确。
   - 记账失败时工具返回 `ledger_failed`，不附着图片（fail-closed）；提交时记账失败抛 `ImageLedgerError`，由 blackboard 记日志。
6. **安全在连接层**：解析后校验全部 A/AAAA（含 IPv4-mapped），拒绝 loopback/私网/link-local/ULA/云元数据/0.0.0.0；固定解析 IP 建连并核对 `getpeername`；重定向手动逐跳、每跳重新校验、限跳数；只 GET，不带 cookie/凭据/自定义 header；先按魔数嗅探再解码。
7. **workspace 级 blob**：同一张图跨会话只存一份；`/i/{session}/{asset}` 路由解析时优先 blobs，旧会话 assets 只读回退。
8. **账本 schema v2**：`render_key` 在 `refs` 主键里（多对多），不再是 `images` 上的 UNIQUE 列；`images.last_seen` 记录最近一次导入或引用。打开 v1 数据库时在一个事务里自动迁移。WAL + busy_timeout + `BEGIN IMMEDIATE`，同一 workspace 的多个会话可以并发写。
9. **迁移可中断重跑**：原子放置 blob（硬链接或临时文件 + rename）→ 校验内容一致 → 写 `legacy:` 引用 → 最后删原件。同名不同内容时保留原件并报告冲突。整个 workspace 都成功后才写 `ledger_epoch`，之前 GC 保持关闭。
10. **GC 按账本活动判断**：只回收账本认识、没有任何引用、且 `max(文件 mtime, last_seen, 最近引用时间)` 早于宽限期的 blob。导入已存在的 blob 会刷新 mtime 和 `last_seen`。删除前先改名隔离，复查通过才删，否则还原；崩溃留下的隔离件下次 GC 先还原。账本不认识的文件（v1 时代从未被引用的）先收养进账本，宽限期从收养时算。

## 三、目录

```
apps/agent/src/agent_app/plugins/builtin_tools/   view_image_tool / url_safety / 注册与配置
apps/agent/src/agent_app/model_provider/          image_lifecycle / image_payload / provider_files
apps/agent/src/agent_app/model_provider/impl/     openai / anthropic 适配器
apps/agent/src/icarus/runtime/                    image_codec / image_ledger / blobs / assets / paths
apps/agent/src/icarus/core/models/                messages（UnknownBlock）/ codec
apps/agent/src/icarus/core/tools/                 types（error_code）/ result_budget
apps/agent/src/agent_app/                         assembly / config
apps/agent/src/agent_app/plugins/                 agent / blackboard / user_input 接线
apps/gateway/src/                                 /i 路由 + session.asset RPC
apps/webui/packages/chat-app/src/ChatImage.tsx    URL 优先 + RPC 回退
apps/webui/server/index.mjs                       /i 代理（保留 immutable 缓存头）
apps/agent/settings.json                          images 配置段
apps/agent/test/**, apps/gateway/test/test_app.py 测试
```

## 四、配置

`apps/agent/settings.json`：

```json
"images": {
  "warm_turns": 2,
  "warm_dimension": 768,
  "warm_bytes": 98304
}
```

插件配置（`runtime.plugin_config.builtin-tools`）：`vision_enabled`、`image_max_dimension`、
`image_max_bytes`、`image_low_dimension`、`image_low_bytes`、`image_format`、
`image_lossless`、`image_max_task_images`、`image_max_task_bytes`（按 task 累计；
旧键 `image_max_turn_images` / `image_max_turn_bytes` 仍可读取）、
`image_max_session_images`、`image_max_session_bytes`、`image_max_calls`。

模型配置：`use_file_ids`（Anthropic Files API，默认 false，上传失败自动回退 base64）。

## 五、测试

```bash
# 定向
PYTHONPATH="apps/agent/src:." apps/agent/.venv/bin/python -m pytest \
  apps/agent/test/icarus/runtime \
  apps/agent/test/agent_app/model_provider \
  apps/agent/test/agent_app/plugins/builtin_tools \
  apps/agent/test/agent_app/plugins/blackboard/test_history_compactor.py \
  -q

# 全量
PYTHONPATH="apps/agent/src:." apps/agent/.venv/bin/python -m pytest apps/agent/test -q
```

导出时状态：全量 **1122 passed**；网关 **6 passed**。

## 六、已知边界

1. `/i` 路由仍带 `session_id` 段，解析已不看会话，可后续简化为 `/i/{asset}`。
2. `prune_images` / `prune_all_images` 只清理旧会话 assets，blob 回收统一归 GC。
3. 会话软删除保留 refs，因此 blob 不会被回收；加"彻底清除"时需同时删 refs 再跑 GC。
4. 用户上传的重编码参数目前用默认 low 档，尚未接 `images` 配置。
5. Playwright 未在导出环境运行；ChatImage 的 URL 优先 + RPC 回退只做了类型检查与 lint。
6. `view_image` 先导入 blob 再记账；记账失败时已落盘的 blob 没有引用，宽限期后由 GC 回收，不会泄漏。
