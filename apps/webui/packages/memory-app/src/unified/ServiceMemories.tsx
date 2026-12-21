import { useEffect, useState } from 'react';
import {
  BookOpen,
  Box,
  CalendarDays,
  ChevronDown,
  ChevronRight,
  LayoutGrid,
  List,
  Maximize2,
  Minimize2,
  Network,
  Plus,
  SlidersHorizontal,
  Upload,
  UsersRound,
  Clock3,
  RefreshCw,
  ScrollText,
  Search,
  X,
} from 'lucide-react';
import {
  navigate,
  returnToList,
  Sheet,
  Workspace,
  WorkspaceLink,
  type WorkspaceProps,
} from '@icarus/ui';

import ServiceEditor, { type Edit } from './ServiceEditor';
import KnowledgeFileEditor from './KnowledgeFileEditor';
import { AttributeLinks, KnowledgeBody, Connections } from './ServiceDetails';
import TopicSidebar, { useTopicDirectory } from './TopicSidebar';
import './library.css';
import ServiceGraph, { graphLink } from './ServiceGraph';
import ChannelBoard, { nodeLabel as label, type BoardEdge } from './ChannelBoard';
import ServiceTrash, { DeleteMemory } from './ServiceTrash';
import ServiceTopics from './ServiceTopics';
import {
  graphPath,
  topicLink,
  topicListLink,
  topicName,
  memoryRoot as root,
  memorySection,
  topicsPath,
  trashPath,
} from './navigation';

const kinds = { event: '事件', rule: '规则', entity: '实体与属性', knowledge: '知识' };
const icons = { event: CalendarDays, rule: ScrollText, entity: Box, knowledge: BookOpen };
const tiers = { short: '短期', mid: '中期', long: '长期' };
const searchModes = { keyword: '关键词搜索', vector: '语义搜索', hybrid: '混合搜索' };
export type MemoryReader = (params: URLSearchParams, signal: AbortSignal) => Promise<unknown>;
export type MemoryWriter = (body: object) => Promise<unknown>;
export type Row = {
  id: string;
  kind: keyof typeof kinds;
  tier: keyof typeof tiers;
  status: 'active' | 'archived';
  source: string;
  title?: string;
  text: string;
  context?: string | null;
  timeText?: string | null;
  attribute?: boolean;
  attrValue?: unknown;
  createdAt?: string;
  updatedAt?: string;
  lastUsedAt?: string | null;
  importance?: number;
  sourceTrust?: number;
  useCount?: number;
  decayDays?: number | null;
  tags?: string[];
};
type Page = {
  writable: boolean;
  knowledgeWritable: boolean;
  items: Row[];
  edges?: BoardEdge[];
  total: number;
  limit: number;
};

function isRow(value: unknown): value is Row {
  if (!value || typeof value !== 'object') return false;
  const row = value as Partial<Row>;
  return (
    typeof row.id === 'string' &&
    !!row.id &&
    typeof row.kind === 'string' &&
    Object.hasOwn(kinds, row.kind) &&
    typeof row.tier === 'string' &&
    Object.hasOwn(tiers, row.tier) &&
    ['active', 'archived'].includes(row.status ?? '') &&
    typeof row.source === 'string' &&
    typeof row.text === 'string' &&
    (row.title === undefined || typeof row.title === 'string') &&
    (row.context == null || typeof row.context === 'string')
  );
}
function parsePage(value: unknown, graph: boolean): Page {
  const data = value as Partial<Page> | null;
  if (
    !data ||
    !Array.isArray(data.items) ||
    !data.items.every(isRow) ||
    typeof data.total !== 'number' ||
    !Number.isSafeInteger(data.total) ||
    data.total < data.items.length ||
    typeof data.limit !== 'number' ||
    !Number.isSafeInteger(data.limit) ||
    data.limit < 1
  )
    throw new Error('记忆服务返回的数据格式不正确。');
  if (graph) {
    const ids = new Set(data.items.map((row) => row.id));
    if (
      ids.size !== data.total ||
      data.items.length !== data.total ||
      !Array.isArray(data.edges) ||
      !data.edges.every(
        (edge) => edge && typeof edge.id === 'string' && ids.has(edge.from) && ids.has(edge.to),
      )
    )
      throw new Error('主题图谱不完整，请重新读取。');
  }
  return {
    writable: data.writable === true,
    knowledgeWritable: data.knowledgeWritable === true,
    items: data.items,
    edges: graph ? data.edges : undefined,
    total: data.total,
    limit: data.limit,
  };
}

function useRead(read: MemoryReader, query: string) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{ query?: string; page?: Page; error?: string }>({});
  const [refreshing, setRefreshing] = useState(false);
  function retry() {
    setRefreshing(true);
    setAttempt((n) => n + 1);
  }
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const params = new URLSearchParams(query);
    setRefreshing(true);
    // Skip a mount cancelled immediately by React StrictMode before issuing the request.
    Promise.resolve()
      .then(() => {
        signal.throwIfAborted();
        return read(params, signal);
      })
      .then((data) => parsePage(data, params.get('view') === 'graph'))
      .then((page) => {
        if (!signal.aborted) {
          setResult({ query, page });
          setRefreshing(false);
        }
      })
      .catch((error) => {
        if (!signal.aborted) {
          setResult({
            query,
            error:
              error instanceof Error && !(error instanceof TypeError)
                ? error.message
                : '暂时无法连接记忆服务。',
          });
          setRefreshing(false);
        }
      });
    return () => controller.abort();
  }, [read, query, attempt]);
  const current = result.query === query ? result : undefined;
  return { page: current?.page, error: current?.error, refreshing, retry };
}

function timestamp(value?: string | null) {
  if (!value || !Number.isFinite(Date.parse(value))) return '';
  return new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(new Date(value));
}
type EditProps = {
  edit?: (value: Edit) => void;
  replaceKnowledge?: (row: Row, content?: string) => void;
};
type DetailProps = EditProps & {
  read: MemoryReader;
  readDetail: MemoryReader;
  write: MemoryWriter;
  remove?: (row: Row) => void;
};
function RecordDetail({
  row,
  edit,
  replaceKnowledge,
  read,
  readDetail,
  write,
  remove,
  refreshBoard,
}: { row: Row; refreshBoard?: () => void } & DetailProps) {
  const reading = row.kind === 'knowledge' && !!refreshBoard;
  const Icon = icons[row.kind];
  const [relations, setRelations] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const ExpandIcon = expanded ? Minimize2 : Maximize2;
  return (
    <>
      <div className="a-memory-scroll">
        <header className="a-profile">
          <span className={`a-profile-mark a-cat-${row.kind}`}>
            <Icon aria-hidden />
          </span>
          <div className="a-profile-head">
            <div className="a-detail-pills">
              <span className={`a-pill ${row.status === 'active' ? 'a-pill-ok' : 'a-pill-muted'}`}>
                {row.status === 'active' ? '活跃' : '已归档'}
              </span>
              <span className="a-pill a-pill-muted">{label(row)}</span>
              <span className="a-pill a-pill-muted">{tiers[row.tier]}</span>
            </div>
            <h2>{row.title || label(row)}</h2>
          </div>
        </header>
        <div className="library-detail-tabs" role="group" aria-label="详情视图">
          <button aria-pressed={!relations} onClick={() => setRelations(false)}>
            内容
          </button>
          <button aria-pressed={relations} onClick={() => setRelations(true)}>
            关联
          </button>
          {reading && (
            <button
              className="kb-expand"
              aria-pressed={expanded}
              onClick={() => setExpanded(!expanded)}
            >
              <ExpandIcon aria-hidden />
              {expanded ? '退出全屏' : '全屏阅读'}
            </button>
          )}
        </div>
        <div hidden={relations}>
          {row.context && (
            <p className="a-condition">
              <b>{row.kind === 'rule' ? '适用条件' : '事件时间'}</b>
              {row.context}
            </p>
          )}
          {row.kind === 'knowledge' && !reading && <p className="a-field-label">知识摘要</p>}
          {!reading && (row.kind !== 'entity' || row.attribute) && (
            <p className="a-entry-content">{row.text}</p>
          )}
          {row.tags?.length ? (
            <div className="library-tags">
              {row.tags.map((t) => (
                <span key={t}>#{t}</span>
              ))}
            </div>
          ) : null}
          {row.kind === 'knowledge' && (
            <KnowledgeBody
              row={row}
              initiallyOpen={reading}
              readDetail={readDetail}
              editText={
                replaceKnowledge && row.status === 'active'
                  ? (text) => replaceKnowledge(row, text)
                  : undefined
              }
            />
          )}
          <details className="library-metadata">
            <summary>元数据</summary>
            <dl className="a-detail-meta">
              {Object.entries({
                知识摘要: reading ? row.text : undefined,
                实体类型: row.kind === 'entity' && !row.attribute ? row.text : undefined,
                创建时间: timestamp(row.createdAt),
                更新时间: timestamp(row.updatedAt),
                最近使用: timestamp(row.lastUsedAt),
                使用次数: row.useCount,
                重要度: row.importance,
                来源可信度: row.sourceTrust,
                来源: row.source === 'manual' ? '手动录入' : row.source,
                衰减周期: row.decayDays == null ? undefined : `${row.decayDays} 天`,
              }).map(
                ([key, value]) =>
                  value !== undefined &&
                  value !== '' && (
                    <div key={key}>
                      <dt>{key}</dt>
                      <dd>{value}</dd>
                    </div>
                  ),
              )}
              <div>
                <dt>ID</dt>
                <dd>
                  <code className="a-mono-id">{row.id}</code>
                </dd>
              </div>
            </dl>
          </details>
          {row.kind === 'entity' && !row.attribute && (
            <AttributeLinks
              row={row}
              read={read}
              readDetail={readDetail}
              write={write}
              editable={!!edit && row.status === 'active'}
              onChange={refreshBoard}
            />
          )}
        </div>
        {relations && <Connections row={row} readDetail={readDetail} />}
        <div className="a-row-actions a-detail-links">
          <WorkspaceLink className="a-secondary" href={graphLink(row.id, 'memory', row.status)}>
            <Network size={15} aria-hidden />
            {row.status === 'active' ? '查看关系图谱' : '查看演化链'}
          </WorkspaceLink>
        </div>
      </div>
      {(edit || replaceKnowledge || remove) && (
        <footer className="a-memory-actions">
          <div className="a-row-actions">
            {remove && (
              <button className="a-secondary a-btn-subtle-danger" onClick={() => remove(row)}>
                移至回收站
              </button>
            )}
            {edit && row.kind !== 'knowledge' && (
              <button className="a-secondary" onClick={() => edit({ action: 'status', row })}>
                {row.status === 'active' ? '归档记忆' : '恢复记忆'}
              </button>
            )}
          </div>
          <div className="a-row-actions">
            {edit && row.kind !== 'knowledge' && row.status === 'active' && (
              <button className="a-primary" onClick={() => edit({ action: 'edit', row })}>
                编辑记忆
              </button>
            )}
            {replaceKnowledge && row.kind === 'knowledge' && row.status === 'active' && (
              <button className="a-primary" onClick={() => replaceKnowledge(row)}>
                替换知识文件
              </button>
            )}
          </div>
        </footer>
      )}
    </>
  );
}
function Message({
  error,
  retry,
  searching,
}: {
  error?: string;
  retry: () => void;
  searching?: boolean;
}) {
  return error ? (
    <div className="a-note">
      <p role="alert">{error}</p>
      <button className="a-secondary" onClick={retry}>
        重新读取
      </button>
    </div>
  ) : (
    <div
      className="a-memory-skeleton"
      role="status"
      aria-label={searching ? '正在搜索服务端记忆' : '正在读取服务端记忆'}
    >
      <span className="visually-hidden">
        {searching ? '正在搜索服务端记忆…' : '正在读取服务端记忆…'}
      </span>
      {Array.from({ length: 6 }, (_, index) => (
        <div key={index} className="a-memory-skeleton-row" aria-hidden="true">
          <span className="a-skel-icon" />
          <span className="a-skel-lines">
            <i style={{ width: `${38 + ((index * 17) % 34)}%` }} />
            <i style={{ width: `${62 + ((index * 13) % 28)}%` }} />
          </span>
          <span className="a-skel-pill" />
        </div>
      ))}
    </div>
  );
}
function LinkedDetail({
  id,
  read,
  status,
  ...detail
}: { id: string; status: string } & DetailProps) {
  const result = useRead(read, new URLSearchParams({ id, status }).toString());
  if (!result.page) return <Message {...result} />;
  const row = result.page.items.find((item) => item.id === id);
  return row ? (
    <RecordDetail row={row} read={read} {...detail} />
  ) : (
    <p className="a-note" role="alert">
      记忆不存在或不可见。
    </p>
  );
}

// Drawer changes reuse the list's batch detail. Filters keep the list mounted
// while useRead cancels requests and hides results from the previous query.
export default function ServiceMemories({
  hash,
  read,
  readDetail,
  write,
  ...workspace
}: WorkspaceProps & {
  read: MemoryReader;
  readDetail: MemoryReader;
  write: MemoryWriter;
}) {
  const params = new URLSearchParams(hash.split('?')[1]);
  const id = params.get('id');
  params.delete('id');
  const path = hash.split('?')[0];
  const graph = path === graphPath;
  const topics = path === topicsPath;
  const trash = path === trashPath;
  const trashPage = params.get('page') ?? '1';
  const section = memorySection(hash);
  const channel = graph && params.get('kind') === 'channel' ? id : params.get('channel');
  const directory = useTopicDirectory(readDetail, topics ? trashPage : '1', channel);
  const topic = directory.selected?.id === channel ? directory.selected : undefined;
  const creating = params.get('create') === '1';
  return (
    <Workspace
      {...workspace}
      title="记忆导航"
      sidebar={
        <TopicSidebar
          directory={directory}
          current={channel}
          section={section.key}
          close={workspace.close}
        />
      }
    >
      {graph ? (
        <ServiceGraph
          params={new URLSearchParams(hash.split('?')[1])}
          read={readDetail}
          channelName={topic?.name}
        />
      ) : topics ? (
        <ServiceTopics
          key={`${trashPage}:${creating}`}
          creating={creating}
          page={trashPage}
          directory={directory}
          write={write}
        />
      ) : trash ? (
        <ServiceTrash
          key={`${params.get('section')}:${trashPage}`}
          page={trashPage}
          topics={params.get('section') === 'topics'}
          refreshTopics={directory.reload}
          read={read}
          write={write}
        />
      ) : (
        <ServiceList
          params={params}
          title={channel ? (topic ? topicName(topic.name) : '主题记忆') : section.name}
          refreshTopics={directory.reload}
          id={id}
          read={read}
          readDetail={readDetail}
          write={write}
        />
      )}
    </Workspace>
  );
}

function ServiceList({
  params,
  title,
  refreshTopics,
  id,
  read,
  readDetail,
  write,
}: {
  params: URLSearchParams;
  title: string;
  refreshTopics: () => void;
  id: string | null;
  read: MemoryReader;
  readDetail: MemoryReader;
  write: MemoryWriter;
}) {
  const channel = params.get('channel');
  // Bare topic links open the board. Old filter and pagination bookmarks stay lists.
  const board = channel && params.size === 1;
  const requestParams = new URLSearchParams(params);
  requestParams.delete('display');
  if (board) requestParams.set('view', 'graph');
  if (!requestParams.has('q')) requestParams.delete('mode');
  const query = requestParams.toString();
  const result = useRead(read, query);
  const { page } = result;
  const current = Number(params.get('page') ?? 1);
  const status = params.get('status') ?? 'active';
  const keyword = params.get('q');
  const searching = keyword !== null;
  const mode = params.get('mode') ?? 'keyword';
  const [draft, setDraft] = useState(keyword ?? '');
  useEffect(() => {
    setDraft(keyword ?? '');
  }, [keyword]);
  const [filterOpen, setFilterOpen] = useState(false);
  const [density, setDensity] = useState<'list' | 'grid'>(() => {
    try {
      return localStorage.getItem('icarus.memory.density') === 'grid' ? 'grid' : 'list';
    } catch {
      return 'list';
    }
  });
  const toggleDensity = (next: 'list' | 'grid') => {
    if (params.get('view') === 'timeline') navigate(link('kind', 'event'));
    setDensity(next);
    try {
      localStorage.setItem('icarus.memory.density', next);
    } catch {
      /* Session only. */
    }
  };
  const [editing, setEditing] = useState<Edit>();
  const [editingFile, setEditingFile] = useState<{ row?: Row; initialText?: string }>();
  const [deleting, setDeleting] = useState<Row>();
  // Back/Forward also closes the routed sheet, without calling Sheet.close.
  useEffect(() => setDeleting(undefined), [id]);
  const edit = page?.writable ? setEditing : undefined;
  const remove = page?.writable ? setDeleting : undefined;
  const replaceKnowledge = page?.knowledgeWritable
    ? (row: Row, initialText?: string) => setEditingFile({ row, initialText })
    : undefined;
  const selected = page?.items.find((item) => item.id === id);
  const list = params.size ? `${root}?${params}` : root;
  function link(key: string, value: string) {
    const next = new URLSearchParams(params);
    if (key !== 'id' && key !== 'mode') next.delete('page');
    if (key === 'kind' || key === 'view') {
      next.delete('kind');
      next.delete('view');
    }
    if (key === 'q') {
      // Search can include archived items but cannot return archived items only.
      if (value && status === 'archived') next.set('status', 'all');
      if (!value && status === 'all') next.delete('status');
    }
    if (value) next.set(key, value);
    else next.delete(key);
    return next.size ? `${root}?${next}` : root;
  }
  function showSaved(key: string, nextStatus: Row['status']) {
    setEditing(undefined);
    setEditingFile(undefined);
    if (board && nextStatus === 'archived') {
      result.retry();
      returnToList(list);
      return;
    }
    if (key === id && (status === nextStatus || status === 'all')) {
      result.retry();
      return;
    }
    const destination = new URLSearchParams({ status: nextStatus, id: key });
    if (channel) destination.set('channel', channel);
    if (query === `status=${nextStatus}`) result.retry();
    navigate(`${root}?${destination}`, !!id);
  }
  function refresh() {
    result.retry();
    refreshTopics();
  }
  if (board) {
    return page?.edges ? (
      <>
        <ChannelBoard
          key={channel}
          title={title}
          listHref={topicListLink(channel)}
          items={page.items}
          edges={page.edges}
          selectedId={id}
          onSelect={(key) => navigate(link('id', key))}
          refresh={refresh}
          refreshing={result.refreshing}
        />
        {panels()}
      </>
    ) : (
      <>
        <div className="a-row library-heading">
          <h1>{title}</h1>
          <WorkspaceLink className="a-secondary" href={topicListLink(channel)}>
            <List aria-hidden />
            列表
          </WorkspaceLink>
        </div>
        <Message {...result} />
      </>
    );
  }
  return (
    <>
      <div className="a-row library-heading">
        <h1>{title}</h1>
        <div className="a-row-actions">
          <button
            className="a-secondary"
            disabled={result.refreshing || (!page && !result.error)}
            aria-label="刷新"
            title="刷新"
            onClick={refresh}
          >
            <RefreshCw className={result.refreshing ? 'spinning' : undefined} aria-hidden />
          </button>
          {channel && (
            <WorkspaceLink className="a-secondary" title="主题图谱" href={topicLink(channel)}>
              <Network aria-hidden />
            </WorkspaceLink>
          )}
          {!channel && page?.knowledgeWritable && (
            <button
              className="a-secondary"
              aria-label="上传知识文件"
              title="上传知识文件"
              onClick={() => setEditingFile({})}
            >
              <Upload aria-hidden />
              <span>上传知识</span>
            </button>
          )}
          {!channel && edit && (
            <button className="a-primary" onClick={() => edit({ action: 'create' })}>
              <Plus aria-hidden />
              新增记忆
            </button>
          )}
        </div>
      </div>
      {page && !edit && !page.knowledgeWritable && <small className="a-hint">当前为只读权限</small>}
      <form
        className="a-finder library-search"
        role="search"
        onSubmit={(event) => {
          event.preventDefault();
          const term = draft.trim();
          if (term === keyword) result.retry();
          else if (term) navigate(link('q', term));
        }}
      >
        <div className="a-search">
          <Search aria-hidden />
          <input
            type="search"
            aria-label="搜索服务端记忆"
            placeholder={
              channel
                ? '在当前主题中搜索…'
                : mode === 'keyword'
                  ? '搜索记忆、人物、知识标题…'
                  : '描述你想找的内容…'
            }
            maxLength={512}
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
          />
          {(draft || searching) && (
            <button
              type="button"
              className="a-clear-query"
              aria-label="清空搜索"
              onClick={() => {
                setDraft('');
                if (searching) navigate(link('q', ''));
              }}
            >
              <X aria-hidden />
            </button>
          )}
        </div>
        <div className="a-select">
          <select
            aria-label="搜索方式"
            value={mode}
            onChange={(event) =>
              navigate(link('mode', event.target.value === 'keyword' ? '' : event.target.value))
            }
          >
            {Object.entries(searchModes).map(([value, name]) => (
              <option key={value} value={value}>
                {name}
              </option>
            ))}
          </select>
          <ChevronDown aria-hidden />
        </div>
        <button className="a-secondary" type="submit" disabled={!draft.trim()}>
          搜索
        </button>
      </form>
      <div className="library-types">
        <div role="group" aria-label="按类型筛选">
          {(
            [
              ['', '全部'],
              ['knowledge', '知识'],
              ['person', '人物'],
              ['event', '事件'],
              ['rule', '规则'],
              ['thing', '事物'],
              ['attribute', '属性'],
            ] as const
          ).map(([value, name]) => {
            const active =
              params.get('view') === 'timeline'
                ? 'event'
                : (params.get('view') ?? params.get('kind') ?? '');
            return (
              <button
                key={name}
                aria-pressed={active === value}
                onClick={() =>
                  navigate(
                    link(['person', 'thing', 'attribute'].includes(value) ? 'view' : 'kind', value),
                  )
                }
              >
                {name}
              </button>
            );
          })}
        </div>
        <button
          className="library-filter"
          title="筛选"
          aria-label="筛选"
          data-active={params.has('tier') || status !== 'active'}
          aria-expanded={filterOpen}
          onClick={() => setFilterOpen(!filterOpen)}
        >
          <SlidersHorizontal aria-hidden />
          {params.has('tier') || status !== 'active' ? '已筛选' : '筛选'}
        </button>
      </div>
      {filterOpen && (
        <div className="a-finder a-service-filters library-filters">
          <div className="a-select">
            <select
              aria-label="记忆层级"
              value={params.get('tier') ?? ''}
              onChange={(e) => navigate(link('tier', e.target.value))}
            >
              <option value="">全部层级</option>
              {Object.entries(tiers).map(([value, name]) => (
                <option key={value} value={value}>
                  {name}
                </option>
              ))}
            </select>
            <ChevronDown aria-hidden />
          </div>
          <div className="a-select">
            <select
              aria-label="记忆状态"
              value={status}
              onChange={(e) => navigate(link('status', e.target.value))}
            >
              <option value="active">活跃</option>
              {searching ? (
                <option value="all">含归档</option>
              ) : (
                <option value="archived">已归档</option>
              )}
            </select>
            <ChevronDown aria-hidden />
          </div>
          <button
            type="button"
            className="a-secondary"
            onClick={() => {
              const next = new URLSearchParams(params);
              for (const key of ['tier', 'status', 'page']) next.delete(key);
              navigate(next.size ? `${root}?${next}` : root);
            }}
          >
            重置筛选
          </button>
        </div>
      )}
      {!page ? (
        <Message {...result} searching={searching} />
      ) : (
        <>
          <div className="a-row a-service-bar">
            <small role="status">
              {params.get('view') === 'timeline' && '事件时间线 · '}
              {searching
                ? `显示 ${page.items.length} 条匹配记忆 · 最多 ${page.limit} 条`
                : `共 ${page.total} 条 · 第 ${current} 页`}
              {result.refreshing ? ' · 更新中…' : ''}
            </small>
            <div className="a-service-bar-controls">
              <div className="a-density-switch" role="group" aria-label="记忆列表视图">
                <button
                  type="button"
                  aria-pressed={density === 'list' && params.get('view') !== 'timeline'}
                  title="紧凑列表"
                  aria-label="紧凑列表"
                  onClick={() => toggleDensity('list')}
                >
                  <List aria-hidden />
                </button>
                <button
                  type="button"
                  aria-pressed={density === 'grid' && params.get('view') !== 'timeline'}
                  title="双列卡片"
                  aria-label="双列卡片"
                  onClick={() => toggleDensity('grid')}
                >
                  <LayoutGrid aria-hidden />
                </button>
                <button
                  type="button"
                  title="事件时间线"
                  aria-label="事件时间线"
                  aria-pressed={params.get('view') === 'timeline'}
                  onClick={() => navigate(link('view', 'timeline'))}
                >
                  <Clock3 aria-hidden />
                </button>
              </div>
              {!searching && (current > 1 || page.total > page.limit) && (
                <div className="a-service-pagination">
                  <button
                    className="a-secondary"
                    disabled={current <= 1}
                    onClick={() => navigate(link('page', String(current - 1)))}
                  >
                    上一页
                  </button>
                  <button
                    className="a-secondary"
                    disabled={current * page.limit >= page.total}
                    onClick={() => navigate(link('page', String(current + 1)))}
                  >
                    下一页
                  </button>
                </div>
              )}
            </div>
          </div>
          {!page.items.length && (
            <p className="a-note">
              {searching
                ? '没有匹配的服务端记忆。'
                : page.total
                  ? '本页已无记录。'
                  : '没有符合条件的服务端记忆。'}
            </p>
          )}
          <div
            className={`a-memory-collection ${params.get('view') === 'timeline' ? 'is-list is-timeline' : 'is-' + density} ${result.refreshing ? 'is-refreshing' : ''}`}
          >
            {page.items.map((row) => {
              const rowLabel = label(row);
              const Icon = rowLabel === '人物' ? UsersRound : icons[row.kind];
              const summary = row.title ? (rowLabel === '人物' ? '' : row.text) : row.context;
              const updated = params.get('view') === 'timeline' ? '' : timestamp(row.updatedAt);
              const hideKind = params.has('kind') || params.has('view');
              const metaParts = [
                ...(hideKind ? [] : [rowLabel]),
                tiers[row.tier],
                ...(row.status === 'archived' || status === 'all'
                  ? [row.status === 'active' ? '活跃' : '已归档']
                  : []),
              ];
              return (
                <WorkspaceLink
                  key={row.id}
                  href={link('id', row.id)}
                  className={`a-item a-memory-row a-cat-${row.kind}`}
                >
                  <Icon aria-hidden />
                  <span className="a-memory-copy">
                    <strong>{row.title || Array.from(row.text).slice(0, 48).join('')}</strong>
                    {summary && <span className="a-summary">{summary}</span>}
                    <small>{metaParts.join(' · ')}</small>
                  </span>
                  {updated && (
                    <time
                      className="library-date"
                      dateTime={row.updatedAt}
                      title={`更新于 ${updated}`}
                    >
                      {updated.split(' ')[0]}
                    </time>
                  )}
                  <ChevronRight className="a-memory-chevron" aria-hidden />
                </WorkspaceLink>
              );
            })}
          </div>
          {panels()}
        </>
      )}
    </>
  );

  function panels() {
    return (
      <>
        {editing && (
          <ServiceEditor
            initial={editing}
            write={write}
            read={read}
            close={() => setEditing(undefined)}
            saved={showSaved}
          />
        )}
        {editingFile && (
          <KnowledgeFileEditor
            row={editingFile.row}
            initialText={editingFile.initialText}
            write={write}
            readDetail={readDetail}
            close={() => setEditingFile(undefined)}
            saved={showSaved}
          />
        )}
        {id && !editing && !editingFile && (
          <Sheet
            key={id}
            drawer
            title="记忆详情"
            className={
              board
                ? selected?.kind === 'knowledge'
                  ? 'board-drawer board-document'
                  : 'board-drawer'
                : undefined
            }
            close={() => {
              if (!board && deleting?.id === id) result.retry();
              returnToList(list);
            }}
          >
            {deleting?.id === id ? (
              <DeleteMemory
                row={deleting}
                write={board ? (body) => write(body).finally(result.retry) : write}
                cancel={() => setDeleting(undefined)}
              />
            ) : selected ? (
              <RecordDetail
                row={selected}
                refreshBoard={board ? result.retry : undefined}
                {...{ edit, replaceKnowledge, read, readDetail, write, remove }}
              />
            ) : board ? (
              <p role="alert">该记忆不在当前主题中。</p>
            ) : searching ? (
              <p role="alert">该记忆不在当前搜索结果中。</p>
            ) : (
              <LinkedDetail
                id={id}
                status={status}
                {...{ edit, replaceKnowledge, read, readDetail, write, remove }}
              />
            )}
          </Sheet>
        )}
      </>
    );
  }
}
