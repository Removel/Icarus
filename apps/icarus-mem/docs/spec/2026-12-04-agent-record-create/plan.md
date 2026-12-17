# Agent 记录与多文件知识创建接口实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem` 实现面向 Agent 的两条组合写入接口（`POST /api/app/records` 与多文件 `POST /api/app/records/knowledge`），支持跨类型记忆与临时 `ref` 互连、多文件显式绑定及跨文件联系、有序 `FOR SHARE` 并发校验、自动 `membership` 写入与整批回滚/Git 补偿，并完成 `main.go` 装配。

**Architecture:** 先在 `internal/platform/docstore` 补充单写锁单提交的多文件 `BeginCommitBatch` 与整批 `Rollback` 会话；再在 `internal/app/create/dto` 实现区分 `null` 与省略、逐元素严格解码的普通记录 DTO、多文件知识 DTO 及公共 `RecordLink` 校验器；随后在 `internal/app/create/service` 新增共享端点加锁（先 `memory` 后 `channel`、UUID 升序、每片 `<= 100`）、`attribute` 跨表 `node_type` 核验、`link` 分片批写与 `decay_days` 策略的编排服务；最后由 `internal/app/create/handler` 挂载两条 HTTP 路由并在 `cmd/icarus-mem/main.go` 装配依赖。

**Tech Stack:** Go `1.27.4`、Gin `v1.12.0`、GORM `v1.31.2`（`gorm.io/gorm/clause`）、`github.com/google/uuid`（UUIDv7）、`internal/platform/docstore`、`internal/apperr`、`internal/response`。

**Spec:** [面向 Agent 的记录创建接口架构设计](./arch.md)

> **实现注记（2026-12-04 收尾整理）**：Task 1～6 已全部完成并经独立审查修复收口；按后续代码整理约定，原规划中的 `dto/record_common*` 已合并入 `dto/common*`，原 `service/common*`、`service/record_common.go` 及分散在 `service/{knowledge,link}.go`、`handler/knowledge.go` 的公共辅助函数已分别收口至 `utils/{common,record}.go` 与 `handler/common.go`。

## Global Constraints

- 全部实现限定在 `apps/icarus-mem` 内，仅使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块，不修改其他应用代码。
- 保留全部既有单类型创建接口（`POST /api/app/{events,rules,entities,knowledge,channels,links}`）的契约与测试 100% 兼容。
- 领域层（`internal/domain/*`）保持单表纯净，不跨包导入其他领域或应用层；不在新编排层中嵌套调用既有 `app/create/service`（避免嵌套独立事务）。
- 不新增表、数据库列、FalkorDB 写图、请求幂等缓存、自动语义去重/合并、后端 LLM 调用或自动向量生成。
- `decay_days` 内部策略按生命周期设计文档（`revision 502`）固定为：`event=14`（7–30 天区间）、`knowledge=90`（90–180 天区间）、`rule=nil`、`entity=nil`（不衰减）。
- `ref` 标签校验为：非空白、无 NUL、UTF-8 字符数 `<= 64`、请求内跨分组唯一。
- 所有单元测试必须在 `DryRun` / 本地临时目录替身下纯离线通过，并通过 `go test -count=1 -race ./...`、`go vet ./...`、`go build` 与 `git diff --check`。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得创建分支、提交、amend、rebase 或 push。

## Review Focus

1. **分组数组显式 `null` 与逐元素 `DisallowUnknownFields` 精确定位**：Go 原生 `[]T` 无法区分省略与 `"events": null`，且整包解码会丢失未知字段下标。必须保留各分组原始 `json.RawMessage` 切片并逐元素用 `decodeCreateRequest` 解码，确保显式 `null` 返回 `100001`、未知字段精确定位为 `events[0].decay_days` / `links[1].to.foo`（Task 2、Task 3、Task 6 覆盖）。
2. **百条极限配额下的 200 端点与 200 `link` 写入分片**：`POST /api/app/records` 最多 100 条新记忆 + 100 条显式 `links`，涉及最多 200 个已有 `memory_id`（超 `GetBatchActiveForShare` 100 上限）和最多 200 条 `link`（超 `LinkService.CreateBatch` 100 上限）。必须按每片 `<= 100` 分片加锁与写入（Task 4 覆盖）。
3. **`attribute` 联系指向已有 `memory_id` 的跨表 `node_type` 核验**：仅有 `memory.GetBatchActiveForShare` 无法判断已有 `entity` 记录是 `node_type=entity` 还是 `node_type=attribute`。编排层必须在同一事务内对 `attribute` 联系涉及的已有端点检查 `memory.kind == "entity"` 并调 `entity.GetBatch` 核实 `from` 为 `entity`、`to` 为 `attribute`（Task 4 覆盖）。
4. **多文件知识上传的 `file_field` 乱序绑定、同批同名冲突与 `multipart` 限流清理**：必须支持 `metadata` 在全部文件之前或之后任意出现；同批两个未指定 `document_path` 的同名文件 `note.md` 必须自动顺延为 `raw/note.md` 和 `raw/note-1.md` 不自踩冲突；任意解码/大小失败必须清理全部已落盘临时上传文件（Task 1、Task 5、Task 6 覆盖）。
5. **PG `unknown` 提交状态与 `docstore` 补偿边界**：知识批量上传在 `BeginCommitBatch` 完成后若 PG 校验或写入确定回滚，必须 `BatchCommitSession.Rollback` 原子退回 `HEAD` 与本批全部文件（返回 `outcome="rolled_back"`）；若 PG 提交或回滚 `unknown`，绝不删除已提交的 Git 文件（返回 `outcome="unknown"` + `ids`）（Task 1、Task 5 覆盖）。

---

### Task 1: 扩展 `docstore` 批量提交与补偿（`BeginCommitBatch`）

**Files:**
- Modify: `apps/icarus-mem/internal/platform/docstore/store.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/session.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/store_test.go`

**Interfaces:**
- Consumes: `apperr.{ErrDocumentStore, ErrDocumentConflict, ErrInvalidDocumentPath, ErrCompensationIncomplete}`, `StagedDocument`, `SavedDocument`, `NormalizePath`, `SanitizeUploadFilename`
- Produces in `internal/platform/docstore`:
  - `type BatchCommitItem struct { Staged *StagedDocument; ExplicitPath *string }`
  - `type BatchCommitSession interface { Saved() []SavedDocument; Rollback(ctx context.Context) error; Close() error }`
  - `DocumentStore` 新增方法：`BeginCommitBatch(ctx context.Context, items []BatchCommitItem) (BatchCommitSession, error)`
  - `func (s *LocalGitStore) BeginCommitBatch(ctx context.Context, items []BatchCommitItem) (BatchCommitSession, error)`

- [x] **Step 1: 在 `store_test.go` 编写 `BeginCommitBatch` 失败测试**

新增测试覆盖：
- `TestBeginCommitBatchVersionsAndAutoDeduplicatesNames`：同批提交 3 个文件（2 个同原文件名 `note.md` 无显式路径 + 1 个显式路径 `guides/sub.md`），验证单次 `git commit` 生成、2 个同名文件自动分配 `raw/note.md` 与 `raw/note-1.md`、3 个条目共享同一 `DocumentRevision` 且各自保留独立 `ContentHash`/`DocumentPath`、仓库工作区干净；
- `TestBeginCommitBatchRejectsDuplicateExplicitAndConflictPaths`：批内显式路径重复或与库内已有文件冲突均返回 `ErrDocumentConflict`，未修改原有文件或留下新 commit；
- `TestBeginCommitBatchRollbackRestoresHeadAndAllFiles`：成功提交后调用 `session.Rollback(context.Background())` 恢复 `HEAD`、清理索引、删除本次全部新增文件及空父目录，且保留仓库中预先存在的无关文件；
- `TestBeginCommitBatchPartialPlacementFailureCleansUp`：模拟批量中第 2 个文件发生冲突或写入失败，验证第 1 个已放置文件与暂存索引被完整清理，并释放锁；
- 保留原有 `TestBeginCommit*` 全部单文件测试不变。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/docstore`
Expected: FAIL（`BatchCommitItem` / `BeginCommitBatch` 未定义）。

- [x] **Step 3: 实现 `BeginCommitBatch` 与 `localBatchCommitSession`**

1. 在 `store.go` 定义 `BatchCommitItem`、`BatchCommitSession`，并在 `DocumentStore` 接口增加 `BeginCommitBatch`；
2. 在 `LocalGitStore.BeginCommitBatch` 中：
   - 校验 `len(items) > 0`、`staged != nil`、批内 `staged` 指针/路径不重复；提前 `NormalizePath` 全部显式路径并检测批内规范化重复（返回 `apperr.ErrDocumentConflict`）；
   - 获取 `s.acquire(ctx)` 锁并按 `s.initialize` 初始化仓库；读取 `parent`；
   - 维护批内 `planned := map[string]bool{}`：显式路径检查 `s.targetPath(rel)`，自动路径在循环试探 `raw/<name>` 时同时避开 `planned[rel]` 与 `s.targetPath(rel)`；
   - 创建父目录并逐个 `moveDocument(item.Staged.TempPath, target)`，记录已放置列表；随后执行一次 `git add -- <allRels...>` 与一次 `git commit --only -m "knowledge: add batch" -- <allRels...>`；读取新 `HEAD` 回填每个 `SavedDocument`；
   - 任意中间失败时，在 `defer` 中按 `commitAttempted` 与已放置文件列表执行补偿（CAS 回退 `HEAD`、对所有已放置路径执行 `git reset parent -- <paths...>` 并删除文件与空父目录）；
3. 在 `session.go` 实现 `localBatchCommitSession`（`Saved()`、`Rollback(ctx)`、`Close()`），`Rollback` 对 `c.saved` 全部 `DocumentPath` 执行 `git rm --cached`（若 `parent == ""`）或 `git reset parent -- <paths...>` 并删除所有目标文件及空父目录。

- [x] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/platform/docstore`
Expected: PASS。

---

### Task 2: 实现公共记录上下文、关系校验器与逐元素严格解码辅助（DTO 公共层）

**Files:**
- Create: `apps/icarus-mem/internal/app/create/dto/record_common.go`
- Create: `apps/icarus-mem/internal/app/create/dto/record_common_test.go`

**Interfaces:**
- Consumes: `dto.{CreateError, CreateIssue, validateCreateMetadata}`, `memory.MemoryCreateRequest`, `link.LinkKey`, `gorm.ErrInvalidData`
- Produces in `internal/app/create/dto`:
  - `type RecordEndpointRef struct { Ref *string \`json:"ref"\`; MemoryID *string \`json:"memory_id"\` }`
  - `type RecordLinkRequest struct { From RecordEndpointRef \`json:"from"\`; To RecordEndpointRef \`json:"to"\`; Category string \`json:"category"\`; Description string \`json:"description"\`; Source string \`json:"source"\` }`
  - `type RecordLinkResultResponse struct { Index int \`json:"index"\`; ID uuid.UUID \`json:"id"\` }`
  - `type RecordMembershipResponse struct { Ref string \`json:"ref"\`; ID uuid.UUID \`json:"id"\` }`
  - `type RecordEndpointTarget struct { Ref string; MemoryID uuid.UUID; IsLocal bool }`
  - `type RecordLinkPlan struct { Index int; From RecordEndpointTarget; To RecordEndpointTarget; Category string; Description string; Source string }`
  - `type RecordNodeMeta struct { Kind string; NodeType string }`
  - `func ValidateRecordTopContext(channelIDStr, sourceRef, objectType string) (uuid.UUID, string, []CreateIssue)`
  - `func ValidateRecordRef(ref, objectType, path string, index *int, seen map[string]int) ([]CreateIssue, bool)`
  - `func DecodeStrictRawSlice(raw json.RawMessage, objectType, fieldPath string) (elems []json.RawMessage, isExplicitNull bool, issue *CreateIssue)`
  - `func DecodeStrictJSONObject(data []byte, dst any) error`
  - `func ValidateRecordLinks(links []RecordLinkRequest, pathPrefix string, localRefs map[string]RecordNodeMeta, requireAtLeastOneLocal, forbidAttribute bool) ([]RecordLinkPlan, *CreateError)`

- [x] **Step 1: 在 `record_common_test.go` 编写失败测试**

测试覆盖：
- `TestDecodeStrictRawSlice`：省略（`len==0`）返回空切片无错；显式 `null` 返回 `isExplicitNull=true`；非数组返回 `CreateIssue`；合法数组返回各元素原始 `json.RawMessage`；
- `TestValidateRecordTopContextAndRef`：缺失或空白 `channel_id`/`source_ref`、`uuid.Nil`、含 NUL、空白 `ref`、超 64 字符 `ref`（65 个中文/ASCII 字符拦截，64 个放行）、跨组 `ref` 重复；
- `TestValidateRecordLinks`：
  - `from`/`to` 同时填 `ref` 与 `memory_id`、都未填、空白 `ref`、非法/零值 `memory_id` 均返回 `100001` 并精确定位 `links[i].from`/`to`；
  - 悬空 `ref`、同 `ref` 自环、同 `memory_id` 自环返回 `100001`；
  - `attribute` 静态检查：`from` 不是 `entity/entity` 或 `to` 不是 `entity/attribute`（含 `event`/`rule`/`knowledge` 作为端点）均返回 `100001`；
  - `requireAtLeastOneLocal=true` 时两端均为 `memory_id` 返回 `100001`；`forbidAttribute=true` 时 `category=attribute` 返回 `100001`；
  - 批内重复关系（`(from, to, category)` 相同）返回带 `gorm.ErrDuplicatedKey` 的冲突错误并精确定位后出现的 `links[i]`。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/dto`
Expected: FAIL（`Record*` 类型与函数未定义）。

- [x] **Step 3: 实现 `internal/app/create/dto/record_common.go`**

按上述接口实现所有公共 DTO 结构、严格解码辅助、上下文与 `ref` 校验、`ValidateRecordLinks`（先收集全部静态 `100001` 错误，无静态错误后再执行批内重边检查返回 `100005`/`gorm.ErrDuplicatedKey`）。注意：`DecodeStrictJSONObject` 使用 `json.NewDecoder` + `DisallowUnknownFields()` 并检查尾随 JSON；`DecodeStrictRawSlice` 通过 `bytes.TrimSpace(raw)` 显式区分 `len == 0`、`bytes.Equal(..., []byte("null"))` 与 JSON 数组。

- [x] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/dto`
Expected: PASS。

---

### Task 3: 实现普通记录创建 DTO（`POST /api/app/records`）

**Files:**
- Create: `apps/icarus-mem/internal/app/create/dto/record.go`
- Create: `apps/icarus-mem/internal/app/create/dto/record_test.go`

**Interfaces:**
- Consumes: `dto.{CreateError, CreateIssue, validateCreateMetadata, RecordLinkRequest, RecordLinkPlan, RecordLinkResultResponse, RecordMembershipResponse, RecordNodeMeta, ValidateRecordTopContext, ValidateRecordRef, DecodeStrictRawSlice, DecodeStrictJSONObject, ValidateRecordLinks}`, `memory.Memory`, `event.{Event, ValidateTimeRange}`, `rule.Rule`, `entity.Entity`, `attributeContainsNUL`
- Produces in `internal/app/create/dto`:
  - `type RecordEventRequest struct { Ref string \`json:"ref"\`; Content string \`json:"content"\`; TimeText *string \`json:"time_text"\`; TimeRange *string \`json:"time_range"\`; Importance *float32 \`json:"importance"\`; SourceTrust *float32 \`json:"source_trust"\`; Source string \`json:"source"\`; Embedding json.RawMessage \`json:"embedding"\` }`
  - `type RecordRuleRequest struct { Ref string \`json:"ref"\`; Content string \`json:"content"\`; Condition *string \`json:"condition"\`; Importance *float32 \`json:"importance"\`; SourceTrust *float32 \`json:"source_trust"\`; Source string \`json:"source"\`; Embedding json.RawMessage \`json:"embedding"\` }`
  - `type RecordEntityRequest struct { Ref string \`json:"ref"\`; NodeType string \`json:"node_type"\`; EntityType *string \`json:"entity_type"\`; Name *string \`json:"name"\`; AttrKey *string \`json:"attr_key"\`; AttrValue json.RawMessage \`json:"attr_value"\`; Tier string \`json:"tier"\`; Importance *float32 \`json:"importance"\`; SourceTrust *float32 \`json:"source_trust"\`; Source string \`json:"source"\`; Embedding json.RawMessage \`json:"embedding"\` }`
  - `type RecordCreateRequest struct { ChannelID string \`json:"channel_id"\`; SourceRef string \`json:"source_ref"\`; Events json.RawMessage \`json:"events"\`; Rules json.RawMessage \`json:"rules"\`; Entities json.RawMessage \`json:"entities"\`; Links json.RawMessage \`json:"links"\` }`
  - `type RecordMemoryRefResponse struct { Ref string \`json:"ref"\`; MemoryID uuid.UUID \`json:"memory_id"\` }`
  - `type RecordCreateResponse struct { Events []RecordMemoryRefResponse \`json:"events"\`; Rules []RecordMemoryRefResponse \`json:"rules"\`; Entities []RecordMemoryRefResponse \`json:"entities"\`; Links []RecordLinkResultResponse \`json:"links"\`; Memberships []RecordMembershipResponse \`json:"memberships"\` }`
  - `type RecordPreparedBatch struct { ChannelID uuid.UUID; SourceRef string; Events []RecordPreparedEvent; Rules []RecordPreparedRule; Entities []RecordPreparedEntity; Links []RecordLinkPlan }`
  - `func DecodeRecordCreateRequest(reader io.Reader) (*RecordCreateRequest, error)`
  - `func (r RecordCreateRequest) Prepare(resolveDecay func(kind, tier string) *float32) (*RecordPreparedBatch, error)`

- [x] **Step 1: 在 `record_test.go` 编写失败测试**

测试覆盖：
- `TestDecodeRecordCreateRequestStrict`：未知顶层字段、尾随内容、嵌套元素未知字段（如 `events[0].decay_days`、`events[0].tier`、`events[0].source_ref`、`events[0].importance_level`、`rules[0].status`、`links[0].importance`）均精确定位报错；
- `TestRecordCreateRequestPrepareValidation`：
  - 分组显式 `null`（`"events": null`）、4 个分组全空/省略、记忆总数 `> 100`、纯 `links` `> 100`（合法 1..100 放行）、`events`+`rules`+`entities`+`links` 混合（100 记忆 + 100 `links` 放行）；
  - 跨组 `ref` 重复定位到后出现条目的 `rules[0].ref` / `entities[0].ref`；
  - `entity`（禁止 `attr_key` 与显式 `"attr_value": null`）和 `attribute`（允许显式 `"attr_value": null`、禁止漏传与 NUL）规则与既有 `entity.go` 一致；
  - 向后 `ref` 引用（`links` 引用 `entities` 或 `rules` 后部元素）放行；
  - `rule.Condition` 纯空白规范化为 `nil`；`event` 固定 `Tier="short"`、`rule` 固定 `Tier="long"`、`decay_days` 通过回调赋值、`source_ref` 统一回填到所有新记忆 `Memory.SourceRef`。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/dto`
Expected: FAIL（`RecordCreateRequest` 等未定义）。

- [x] **Step 3: 实现 `internal/app/create/dto/record.go`**

实现严格分组解码、各分组字段校验（复用 `validateCreateMetadata`、`event.ValidateTimeRange`、`attributeContainsNUL`）、`ref` 跨组唯一索引建立、`ValidateRecordLinks(..., false, false)` 与响应/准备批次模型构建。注意：`Prepare` 中先用占位的有效 `DecayDays`（如 `json.RawMessage("null")`）复用 `validateCreateMetadata`，最终通过 `resolveDecay(kind, tier)` 计算并校验真实 `Memory.DecayDays`（有限正数或 `nil`）。

- [x] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/dto`
Expected: PASS。

---

### Task 4: 实现共享记录事务校验、`decay_days` 策略与 `RecordCreateService`

**Files:**
- Create: `apps/icarus-mem/internal/app/create/service/record_common.go`
- Create: `apps/icarus-mem/internal/app/create/service/record.go`
- Create: `apps/icarus-mem/internal/app/create/service/record_test.go`

**Interfaces:**
- Consumes: `dto.{RecordCreateRequest, RecordPreparedBatch, RecordCreateResponse, RecordLinkPlan, CreateError, CreateIssue}`, `memory.MemoryService`, `channel.ChannelService`, `event.EventService`, `rule.RuleService`, `entity.EntityService`, `link.{Link, LinkKey, LinkService}`, `apperr`, `utils.UnavailableCreate`
- Produces in `internal/app/create/service`:
  - `func ResolveRecordDecayDays(kind, tier string) *float32`
  - `func validateRecordEndpointsInTx(ctx context.Context, tx *gorm.DB, memorySvc *memory.MemoryService, channelSvc *channel.ChannelService, entitySvc *entity.EntityService, linkSvc *link.LinkService, channelID uuid.UUID, localMeta map[string]dto.RecordNodeMeta, links []dto.RecordLinkPlan, linkPathPrefix string) error`
  - `func buildMembershipLinks(memories []memory.Memory, channelID uuid.UUID, sourceRef string) []link.Link`
  - `func createLinksInChunks(ctx context.Context, tx *gorm.DB, linkSvc *link.LinkService, items []link.Link) error`
  - `type RecordCreateService struct { ... }`
  - `func NewRecordCreateService(db *gorm.DB, memorySvc *memory.MemoryService, channelSvc *channel.ChannelService, eventSvc *event.EventService, ruleSvc *rule.RuleService, entitySvc *entity.EntityService, linkSvc *link.LinkService) *RecordCreateService`
  - `func (s *RecordCreateService) CreateRecords(ctx context.Context, req dto.RecordCreateRequest) (*dto.RecordCreateResponse, error)`

- [x] **Step 1: 在 `record_test.go` 编写失败测试**

测试覆盖：
- `TestResolveRecordDecayDays`：`event -> 14`、`knowledge -> 90`、`rule -> nil`、`entity -> nil`；
- `TestRecordCreateServiceMixedSuccessAndPureLinks`：
  - 混合创建 `event`+`rule`+`entity`+`attribute`+显式 `links`（含向后 `ref` 和已有 `memory_id`）+自动 `memberships`（`source="harness"`、`source_ref=顶层`、`category="membership"`），验证单事务提交、按固定顺序（`memory -> channel -> entity(若含 attribute) -> link`）查询、返回顺序与 `ref -> memory_id` 一致、所有 5 个响应数组均非 `nil`；
  - 纯 `links` 模式（无新记忆）不写 `memory`/副表，不生成 `membership`，仅在已有 `memory` 之间写入 `link`；
- `TestRecordCreateServiceChunked200EndpointsAnd200Links`：
  - 100 条新记忆 + 100 条引用 200 个不重复已有 `memory_id` 的显式 `links`，验证 `GetBatchActiveForShare` 自动分 2 片（`<= 100`）查询、共 200 条 `link`（100 显式 + 100 `membership`）自动分片写入不超上限；
- `TestRecordCreateServiceEndpointAndAttributeErrors`：
  - `channel_id` 不存在/非活跃返回 `100004`；
  - 已有 `memory_id` 不存在/非活跃返回 `200001` 并精确定位 `links[i].from`/`to`；
  - `attribute` 联系的已有 `memory_id` 为 `event` 或 `entity.node_type` 不匹配（如 `from` 为 `attribute`、`to` 为 `entity`）返回 `100001`；
  - 库内 `FindActiveDuplicates` 命中返回 `100005`；
  - 事务开启前校验失败 `tx.begins == 0`；事务内失败 `tx.rollbacks == 1`；提交或回滚失败升级为 `Outcome="unknown"` 且返回已分配的 `IDs`。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/service`
Expected: FAIL（`RecordCreateService` 等未定义）。

- [x] **Step 3: 实现 `record_common.go` 与 `record.go`**

1. 在 `record_common.go` 实现 `ResolveRecordDecayDays`、`chunkUUIDs`、`validateRecordEndpointsInTx`、`buildMembershipLinks`（固定 `Description: "归属到当前 channel"`、`Source: "harness"`、`Status: "active"`、`SourceRef: &sourceRef`）、`createLinksInChunks`（每片 `<= 100`）；
2. 在 `record_common.go` 的 `validateRecordEndpointsInTx` 中：
   - 收集并按 UUID 升序排序显式 `links` 引用的全部去重 `memory_id`；分片（`<= 100`）调用 `memorySvc.GetBatchActiveForShare`；
   - 再调用 `channelSvc.GetBatchActiveForShare(ctx, tx, []uuid.UUID{channelID})` 校验活跃 `channel`；
   - 若同时缺失按既有约定确定主业务码（仅 `memory` 缺 -> `200001`，含 `channel` 缺 -> `100004`），详情全部写入 `CreateError.Issues`；
   - 收集所有 `Category == "attribute"` 且端点为 `IsLocal == false` 的 `memory_id`：先检查查到的 `memory.Kind == "entity"`，再调 `entitySvc.GetBatch`（分片 `<= 100`）核实 `from` 的 `NodeType == "entity"`、`to` 的 `NodeType == "attribute"`；
   - 此时本地 `ref` 尚未写入但已确定合法，解析已有端点的 `FindActiveDuplicates` 查询（仅针对**两端均为已有 `memory_id`** 的显式 `links` 即可，因为含新建 UUIDv7 端点的 `link` 不可能已存在库中；分片 `<= 100` 查重，定位冲突条目的 `linkPathPrefix[i]` 返回 `100005`）。
3. 在 `record.go` 实现 `RecordCreateService.CreateRecords`：开启单一 PG 事务，依次调用 `validateRecordEndpointsInTx` -> `memorySvc.CreateBatch`（回填 UUIDv7 与 `ref -> id` 映射）-> 按非空分组分别调用 `eventSvc`/`ruleSvc`/`entitySvc.CreateBatch` -> 解析显式 `links` + 拼接 `memberships` -> `createLinksInChunks` -> `tx.Commit()`；各阶段失败正确设置 `Stage`、`Outcome`（`not_applied` / `rolled_back` / `unknown`）和已分配的 `IDs`。

- [x] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/service`
Expected: PASS。

---

### Task 5: 实现多文件知识上传 DTO 与 `RecordKnowledgeService`

**Files:**
- Create: `apps/icarus-mem/internal/app/create/dto/record_knowledge.go`
- Create: `apps/icarus-mem/internal/app/create/dto/record_knowledge_test.go`
- Create: `apps/icarus-mem/internal/app/create/service/record_knowledge.go`
- Create: `apps/icarus-mem/internal/app/create/service/record_knowledge_test.go`

**Interfaces:**
- Consumes: `dto.{CreateError, CreateIssue, validateCreateMetadata, RecordLinkRequest, RecordLinkPlan, RecordLinkResultResponse, RecordMembershipResponse, RecordNodeMeta, ValidateRecordTopContext, ValidateRecordRef, DecodeStrictRawSlice, DecodeStrictJSONObject, ValidateRecordLinks}`, `docstore.{DocumentStore, StagedDocument, BatchCommitItem, BatchCommitSession, NormalizePath}`, `knowledge.{Knowledge, KnowledgeResponse, KnowledgeService, NewKnowledgeResponse}`, `memory.{Memory, MemoryService}`, `channel.ChannelService`, `link.LinkService`, `service.{ResolveRecordDecayDays, validateRecordEndpointsInTx, buildMembershipLinks, createLinksInChunks}`
- Produces in `internal/app/create/dto`:
  - `type RecordKnowledgeItemRequest struct { Ref string \`json:"ref"\`; FileField string \`json:"file_field"\`; Title string \`json:"title"\`; Description string \`json:"description"\`; Tags []string \`json:"tags"\`; Importance *float32 \`json:"importance"\`; SourceTrust *float32 \`json:"source_trust"\`; Source string \`json:"source"\`; DocumentPath *string \`json:"document_path"\` }`
  - `type RecordKnowledgeRequest struct { ChannelID string \`json:"channel_id"\`; SourceRef string \`json:"source_ref"\`; Items json.RawMessage \`json:"items"\`; Links json.RawMessage \`json:"links"\` }`
  - `type RecordKnowledgeSummary struct { Title string \`json:"title"\`; DocumentPath string \`json:"document_path"\`; DocumentRevision string \`json:"document_revision"\`; ContentHash string \`json:"content_hash"\` }`
  - `type RecordKnowledgeItemResponse struct { Ref string \`json:"ref"\`; MemoryID uuid.UUID \`json:"memory_id"\`; Knowledge RecordKnowledgeSummary \`json:"knowledge"\` }`
  - `type RecordKnowledgeResponse struct { Items []RecordKnowledgeItemResponse \`json:"items"\`; Links []RecordLinkResultResponse \`json:"links"\`; Memberships []RecordMembershipResponse \`json:"memberships"\` }`
  - `func DecodeRecordKnowledgeRequest(data []byte) (*RecordKnowledgeRequest, error)`
  - `func (r RecordKnowledgeRequest) Prepare(resolveDecay func(kind, tier string) *float32) (*RecordKnowledgePreparedBatch, error)`
- Produces in `internal/app/create/service`:
  - `type UploadedKnowledgeFile struct { FieldName string; Filename string; Content io.Reader }`
  - `type RecordKnowledgeService struct { ... }`
  - `func NewRecordKnowledgeService(db *gorm.DB, memorySvc *memory.MemoryService, channelSvc *channel.ChannelService, knowledgeSvc *knowledge.KnowledgeService, linkSvc *link.LinkService, docStore docstore.DocumentStore) *RecordKnowledgeService`
  - `func (s *RecordKnowledgeService) Available() error`
  - `func (s *RecordKnowledgeService) MaxFileBytes() int64`
  - `func (s *RecordKnowledgeService) CreateKnowledgeRecords(ctx context.Context, req dto.RecordKnowledgeRequest, files map[string]UploadedKnowledgeFile) (*dto.RecordKnowledgeResponse, error)`

- [x] **Step 1: 编写 `record_knowledge_test.go`（DTO 与 Service）失败测试**

测试覆盖：
- DTO（`dto/record_knowledge_test.go`）：
  - `items` 为空/`null`/`> 20` 拦截；`file_field` 为空、为 `"metadata"`、批内重复拦截；
  - `items[i]` 禁止 `tier`、`decay_days`、`embedding`、`document_revision`、`content_hash`、`file_ref`；
  - `document_path` 越界或批内规范化后重复（返回 `100005`）；
  - `links`：允许本次文件间相互关联和文件关联已有 `memory_id`；拒绝两端均为已有 `memory_id`、拒绝自环、拒绝 `category="attribute"`、拒绝悬空 `ref`、拒绝批内重边；
- Service（`service/record_knowledge_test.go`）：
  - 1 个与 3 个文件（含 2 个同名文件 + 1 个显式路径 + 文件间 `link` + 文件到已有 `memory_id` `link`）成功落盘、单次 Git commit、PG 单事务写入 `memory`+`knowledge`+`links`+`memberships`，所有响应字段回填真实版本/指纹；
  - 缺失匹配文件（`100002`）、多余未声明文件（`100003`）、空文件（`100001`）、单文件超限（`100001`）；
  - `BeginCommitBatch` 冲突返回 `100005`（`Outcome="not_applied"`）；
  - PG 校验缺失 `channel`/`memory` 或写表失败时触发 `BatchCommitSession.Rollback` 清理本批全部新增文件与 Git commit，返回 `Outcome="rolled_back"`；
  - PG 提交结果未知或 `Rollback` 失败时返回 `Outcome="unknown"` 且保留文件与 Git commit 不误删，所有 staging 临时文件清理干净。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/dto ./internal/app/create/service`
Expected: FAIL（`RecordKnowledge*` 未定义）。

- [x] **Step 3: 实现 `dto/record_knowledge.go` 与 `service/record_knowledge.go`**

在 `service/record_knowledge.go` 中：
1. 检查 `Available()`、调用 `req.Prepare(ResolveRecordDecayDays)`；
2. 核对 `files` map 与 `prepared.Items` 的 `FileField` 一一匹配（缺文件 `100002`，未声明字段 `100003`，空文件名/nil Reader `100002`）；
3. 逐个无锁调用 `s.docStore.Stage(ctx, f.Filename, f.Content)`（全部挂 `defer staged.Cleanup()`），任意阶段失败映射对应 `stage`（`validate` vs `stage_document`）；
4. 调用 `s.docStore.BeginCommitBatch(ctx, commitItems)`（挂 `defer session.Close()`），将返回的 `SavedDocument` 回填各 `knowledge` 的 `DocumentPath`/`DocumentRevision`/`ContentHash`；
5. 开启单一 PG 事务，依次调用 `validateRecordEndpointsInTx`（prefix `"metadata.links"`）-> `memorySvc.CreateBatch` -> `knowledgeSvc.CreateBatch` -> 解析 `links` + 拼接 `memberships` -> `createLinksInChunks` -> `tx.Commit()`；
6. 若 PG 事务确定未提交/已回滚，调用 `session.Rollback(context.WithoutCancel(ctx))` 并按结果决定 `Outcome="rolled_back"` 或 `"unknown"`；若 PG 提交/回滚本身 `unknown`，保留 Git 提交直接返回 `Outcome="unknown"` 与已分配 `IDs`。

- [x] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/dto ./internal/app/create/service`
Expected: PASS。

---

### Task 6: 实现 HTTP Handlers、装配 `cmd/icarus-mem/main.go` 并全量验证

**Files:**
- Create: `apps/icarus-mem/internal/app/create/handler/record.go`
- Create: `apps/icarus-mem/internal/app/create/handler/record_test.go`
- Create: `apps/icarus-mem/internal/app/create/handler/record_knowledge.go`
- Create: `apps/icarus-mem/internal/app/create/handler/record_knowledge_test.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main_test.go`

**Interfaces:**
- Consumes: `service.{RecordCreateService, RecordKnowledgeService, UploadedKnowledgeFile}`, `dto.{DecodeRecordCreateRequest, DecodeRecordKnowledgeRequest}`, `response.{Wrap, Success}`, `apperr`
- Produces in `internal/app/create/handler`:
  - `type RecordCreateHandler struct { ... }`
  - `func NewRecordCreateHandler(service *service.RecordCreateService) *RecordCreateHandler`
  - `func (h *RecordCreateHandler) RegisterRoutes(router gin.IRouter)`（注册 `POST /records`）
  - `type RecordKnowledgeHandler struct { ... }`
  - `func NewRecordKnowledgeHandler(service *service.RecordKnowledgeService) *RecordKnowledgeHandler`
  - `func (h *RecordKnowledgeHandler) RegisterRoutes(router gin.IRouter)`（注册 `POST /records/knowledge`）

- [x] **Step 1: 编写 `handler/record_test.go`、`handler/record_knowledge_test.go` 与 `main_test.go` 失败测试**

测试覆盖：
- `handler/record_test.go`：
  - `POST /api/app/records` 解码失败（空体 `100002`、非法 JSON/尾随/未知字段 `100003`、分组显式 `null` `100001`、嵌套未知字段定位 `events[0].decay_days`）、未配置 DB 返回 `900002`、完整写入返回 HTTP 200 + `code=0`；
- `handler/record_knowledge_test.go`：
  - `POST /api/app/records/knowledge` 支持 `metadata` 在前、在后或夹在多个文件中间；
  - 缺失 `metadata`（`100002`）、重复 `metadata` 或文件字段（`100003`）、多余未知表单字段（`100003`）、缺文件名（`100002`）、`metadata` 超 1 MiB（`100001`）、文件数超过 20 个提前截断清理、单文件超限（`100001`）、全部错误路径下 `os.ReadDir(tmp)` 不残留上传临时文件；
  - 多文件 + 跨文件 `links` 完整请求成功返回 HTTP 200 + `code=0`；
- `cmd/icarus-mem/main_test.go`：
  - 验证 `POST /api/app/records` 与 `POST /api/app/records/knowledge` 在无 DB/无 docstore 时均返回 HTTP 200 + `code=900002`，且所有旧路由（`/api/app/events`, `/api/app/knowledge`, `/api/app/channels`, `/api/app/links` 等）保持完全兼容。

- [x] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/handler ./cmd/icarus-mem`
Expected: FAIL（新 handler 与路由未注册）。

- [x] **Step 3: 实现 `handler/record.go`、`handler/record_knowledge.go` 并更新 `cmd/icarus-mem/main.go`**

1. `handler/record.go`：用 `response.Wrap` 处理 `POST /records`，调 `dto.DecodeRecordCreateRequest`（失败包成 `*apperr.Error` + `*dto.CreateError` 精确定位 `decode` 阶段字段），再调 `h.service.CreateRecords` 返回 `response.Success`；
2. `handler/record_knowledge.go`：用 `response.Wrap` 处理 `POST /records/knowledge`，设置总请求体上限 `20*maxFileBytes + metadataLimit + (64 << 10)`，流式逐 part 读取（限制最多 20 个文件 part + 1 个 `metadata` part，所有临时文件通过 `defer` 关闭并 `os.Remove`），严格解码 `metadata`，校验后 `Seek(0, io.SeekStart)` 传给 `h.service.CreateKnowledgeRecords`；
3. `cmd/icarus-mem/main.go`：在 `registerRoutes` 中构造 `recordCreateService`（仅在 `connection != nil` 时构造，与既有 service 一致）与 `recordKnowledgeService`，在 `appRoutes` 挂载 `NewRecordCreateHandler` 与 `NewRecordKnowledgeHandler`。

- [x] **Step 4: 运行全量验证与检查**

Run:
```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem
go test -count=1 -race ./...
go vet ./...
go build -o /tmp/icarus-mem-check ./cmd/icarus-mem && rm -f /tmp/icarus-mem-check
git diff --check
```
Expected: 全部包测试通过、`go vet` 无输出、`go build` 成功、`git diff --check` 无输出。
