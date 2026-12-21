import { useEffect, useRef, useState } from 'react';
import { ChevronDown, Search, FolderOpen, ArrowUpRight, ArrowDownLeft } from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import { memoryRoot, topicLink, topicName } from './navigation';
import KnowledgeMarkdown from './KnowledgeMarkdown';
import type { MemoryReader, MemoryWriter, Row } from './ServiceMemories';

type DetailProps = { row: Row; readDetail: MemoryReader };
type Attribute = Pick<Row, 'id' | 'status' | 'title' | 'text'>;
type State<T> = { value?: T; error?: string };

function errorText(error: unknown, fallback: string) {
  return error instanceof Error && !(error instanceof TypeError) ? error.message : fallback;
}

function useDetail<T>(
  { row, readDetail }: DetailProps,
  section: 'attributes' | 'content' | 'connections',
  parse: (data: unknown) => T,
  enabled = true,
) {
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<State<T>>({});
  const { id, status } = row;
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const { signal } = controller;
    Promise.resolve()
      .then(() => {
        signal.throwIfAborted();
        return readDetail(new URLSearchParams({ section, id, status }), signal);
      })
      .then(parse)
      .then((value) => {
        if (!signal.aborted) setState({ value });
      })
      .catch((error) => {
        if (!signal.aborted) setState({ error: errorText(error, '暂时无法读取，请重试。') });
      });
    return () => controller.abort();
  }, [attempt, enabled, id, status, readDetail, section, parse]);
  function reload() {
    setState({});
    setAttempt((n) => n + 1);
  }
  return { ...state, reload };
}

function parseContent(data: unknown) {
  if (!data || typeof data !== 'object' || !('content' in data) || typeof data.content !== 'string')
    throw new Error('正文响应格式不正确。');
  return data.content;
}

export function KnowledgeBody({
  editText,
  initiallyOpen = false,
  ...props
}: DetailProps & { initiallyOpen?: boolean; editText?: (content: string) => void }) {
  const [open, setOpen] = useState(initiallyOpen);
  const [source, setSource] = useState(false);
  const detail = useDetail(props, 'content', parseContent, open);
  return (
    <section className="a-service-section" aria-label="知识正文">
      {!initiallyOpen && (
        <div className="a-row a-section-head">
          <h3>知识正文</h3>
          {!open && (
            <button className="a-secondary" onClick={() => setOpen(true)}>
              阅读正文
            </button>
          )}
        </div>
      )}
      {open &&
        (detail.error ? (
          <div className="a-note">
            <p role="alert">{detail.error}</p>
            <button className="a-secondary" onClick={detail.reload}>
              重新读取正文
            </button>
          </div>
        ) : detail.value === undefined ? (
          <p role="status">正在读取正文…</p>
        ) : detail.value === '' ? (
          <p className="a-detail-empty">这篇知识没有正文。</p>
        ) : (
          <>
            <div className="kb-reader-actions">
              <button className="a-secondary" onClick={() => setSource(!source)}>
                {source ? '阅读模式' : '查看原文'}
              </button>
              {editText && (
                <button className="a-secondary" onClick={() => editText(detail.value!)}>
                  编辑正文
                </button>
              )}
            </div>
            {source ? (
              <pre className="a-entry-content a-knowledge-body">{detail.value}</pre>
            ) : (
              <KnowledgeMarkdown text={detail.value} />
            )}
          </>
        ))}
    </section>
  );
}

const relationLabels = {
  related: '相关',
  identity: '同一身份',
  attribute: '属性',
  evolution: '演化',
  membership: '主题归属',
};
type Related = {
  id: string;
  kind: 'channel' | 'memory';
  status: string;
  label: string;
  category: keyof typeof relationLabels;
  direction: 'in' | 'out';
  description?: string;
};
type Links = { topics: { id: string; name: string | null }[]; related: Related[] };
function parseLinks(data: unknown) {
  const value = data as Links;
  if (!Array.isArray(value?.topics) || !Array.isArray(value?.related))
    throw Error('关联数据格式有误。');
  return value;
}

export function Connections(props: DetailProps) {
  const detail = useDetail(props, 'connections', parseLinks);
  if (detail.error)
    return (
      <div className="a-note">
        <p role="alert">{detail.error}</p>
        <button onClick={detail.reload}>重试</button>
      </div>
    );
  if (!detail.value) return <p role="status">正在读取关联…</p>;
  const { topics, related } = detail.value;
  return (
    <div className="library-connections">
      <h3>所属主题</h3>
      <div className="library-tags">
        {topics.map((t) =>
          t.name === null ? (
            <span key={t.id} title={t.id}>
              主题不可用
            </span>
          ) : (
            <WorkspaceLink key={t.id} href={topicLink(t.id)}>
              <FolderOpen aria-hidden />
              {topicName(t.name)}
            </WorkspaceLink>
          ),
        )}
        {!topics.length && <small>未关联主题</small>}
      </div>
      <h3>直接关联</h3>
      {!related.length && <small>暂无其他关联</small>}
      {related.map((peer) => {
        const outgoing = peer.direction === 'out';
        const Icon = outgoing ? ArrowUpRight : ArrowDownLeft;
        return (
          <WorkspaceLink
            key={`${peer.kind}:${peer.id}:${peer.category}:${peer.direction}`}
            className="library-related"
            href={
              peer.kind === 'channel'
                ? topicLink(peer.id)
                : `${memoryRoot}?${new URLSearchParams({ id: peer.id, status: peer.status })}`
            }
          >
            <Icon aria-label={outgoing ? '指向' : '来自'} />
            <span>
              <strong>{peer.kind === 'channel' ? topicName(peer.label) : peer.label}</strong>
              {peer.description && <small>{peer.description}</small>}
            </span>
            <small>
              {relationLabels[peer.category]}
              {peer.status === 'archived' ? ' · 已归档' : ''}
            </small>
          </WorkspaceLink>
        );
      })}
    </div>
  );
}

function parseAttributes(data: unknown): Attribute[] {
  const items = (data as { attributes?: unknown } | null)?.attributes;
  if (
    !Array.isArray(items) ||
    !items.every(
      (item) =>
        item &&
        typeof item.id === 'string' &&
        typeof item.title === 'string' &&
        typeof item.text === 'string' &&
        ['active', 'archived'].includes(item.status),
    )
  )
    throw new Error('属性响应格式不正确。');
  return items;
}

export function AttributeLinks({
  read,
  write,
  editable,
  onChange,
  ...props
}: DetailProps & {
  read: MemoryReader;
  write: MemoryWriter;
  editable: boolean;
  onChange?: () => void;
}) {
  const detail = useDetail(props, 'attributes', parseAttributes);
  const [keyword, setKeyword] = useState('');
  const [query, setQuery] = useState<{ term: string }>();
  const [results, setResults] = useState<State<Row[]>>({});
  const [chosen, setChosen] = useState('');
  const [detach, setDetach] = useState<Attribute>();
  const [notice, setNotice] = useState('');
  const [failure, setFailure] = useState('');
  const [blocked, setBlocked] = useState(false);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);

  useEffect(() => {
    if (!query) return;
    const controller = new AbortController();
    const { signal } = controller;
    const params = new URLSearchParams({ q: query.term, view: 'attribute', status: 'active' });
    read(params, signal)
      .then((data) => {
        if (signal.aborted) return;
        const items = (data as { items?: Row[] } | null)?.items;
        if (!Array.isArray(items)) throw new Error('属性搜索响应格式不正确。');
        setResults({
          value: items.filter(
            (row) => row.kind === 'entity' && row.attribute && row.status === 'active',
          ),
        });
      })
      .catch((error) => {
        if (!signal.aborted) setResults({ error: errorText(error, '暂时无法搜索属性，请重试。') });
      });
    return () => controller.abort();
  }, [query, read]);

  async function change(action: 'attach' | 'detach', attributeId: string) {
    if (!attributeId || pending.current || blocked) return;
    pending.current = true;
    setBusy(true);
    setFailure('');
    setNotice('');
    try {
      const result = (await write({
        kind: 'attribute-link',
        action,
        entityId: props.row.id,
        attributeId,
      })) as { outcome?: string } | null;
      if (result?.outcome === 'saved') {
        setNotice(action === 'attach' ? '属性已关联。' : '关联已解除，属性记录仍保留。');
        onChange?.();
        setChosen('');
        setDetach(undefined);
      } else if (result?.outcome === 'rejected') {
        setFailure('未修改关联，请检查属性状态及写入权限后重试。');
      } else {
        setBlocked(true);
        setFailure(
          result?.outcome === 'graph'
            ? '数据库已更新，但图同步未确认。请勿重复提交。'
            : '关联结果未能确认。请勿重复提交；下方会重新读取当前关系。',
        );
      }
    } catch {
      setBlocked(true);
      setFailure('关联结果未能确认。请勿重复提交；下方会重新读取当前关系。');
    } finally {
      pending.current = false;
      setBusy(false);
      detail.reload();
    }
  }

  const candidates = results.value?.filter(
    (item) => !detail.value?.some(({ id }) => id === item.id),
  );
  return (
    <section className="a-service-section" aria-labelledby="service-attribute-title">
      <h3 id="service-attribute-title">关联属性</h3>
      {notice && <p role="status">{notice}</p>}
      {failure && <p role="alert">{failure}</p>}
      {detail.error ? (
        <div className="a-note">
          <p role="alert">{detail.error}</p>
          <button className="a-secondary" onClick={detail.reload}>
            重新读取关联
          </button>
        </div>
      ) : !detail.value ? (
        <p role="status">正在读取关联属性…</p>
      ) : (
        <>
          {!detail.value.length && <p className="a-detail-empty">还没有关联属性。</p>}
          {!!detail.value.length && (
            <ul className="a-attr-list">
              {detail.value.map((item) => (
                <li className="a-attr-row" key={item.id}>
                  <span className="a-attr-copy">
                    <strong>{item.title}</strong>：{item.text}
                    {item.status === 'archived' && (
                      <>
                        {' '}
                        <span className="a-pill a-pill-muted">已归档</span>
                      </>
                    )}
                  </span>
                  {editable && !blocked && (
                    <button
                      className="a-secondary"
                      aria-label={`解除关联：${item.title}`}
                      disabled={busy}
                      onClick={() => setDetach(item)}
                    >
                      解除关联
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {editable &&
            !blocked &&
            (detach ? (
              <div className="a-confirm-inline">
                <p>解除「{detach.title}」的关联？不会删除属性记录。</p>
                <div className="a-row-actions">
                  <button
                    className="a-primary"
                    disabled={busy}
                    onClick={() => void change('detach', detach.id)}
                  >
                    确认解除关联
                  </button>
                  <button
                    className="a-secondary"
                    disabled={busy}
                    onClick={() => setDetach(undefined)}
                  >
                    取消解除
                  </button>
                </div>
              </div>
            ) : (
              <>
                <form
                  className="a-finder a-attr-search"
                  onSubmit={(event) => {
                    event.preventDefault();
                    if (!keyword.trim()) return;
                    setResults({});
                    setChosen('');
                    setQuery({ term: keyword.trim() });
                  }}
                >
                  <div className="a-search">
                    <Search aria-hidden />
                    <input
                      aria-label="搜索已有属性"
                      placeholder="输入属性关键词"
                      maxLength={128}
                      value={keyword}
                      disabled={busy}
                      onChange={(event) => setKeyword(event.target.value)}
                    />
                  </div>
                  <button className="a-secondary" disabled={busy || !keyword.trim()}>
                    搜索属性
                  </button>
                </form>
                {results.error ? (
                  <p role="alert">{results.error}</p>
                ) : candidates?.length ? (
                  <div className="a-attr-attach">
                    <label>
                      选择已有属性
                      <span className="a-select">
                        <select
                          value={chosen}
                          disabled={busy}
                          onChange={(event) => setChosen(event.target.value)}
                        >
                          <option value="">请选择</option>
                          {candidates.map((item) => (
                            <option key={item.id} value={item.id}>
                              {item.title}：{item.text.slice(0, 80)}（{item.id.slice(-8)}）
                            </option>
                          ))}
                        </select>
                        <ChevronDown aria-hidden />
                      </span>
                    </label>
                    <button
                      className="a-primary"
                      disabled={busy || !candidates.some(({ id }) => id === chosen)}
                      onClick={() => void change('attach', chosen)}
                    >
                      关联所选属性
                    </button>
                  </div>
                ) : results.value ? (
                  <p className="a-detail-empty">
                    本次搜索没有可关联的活跃属性，请尝试更具体的关键词。
                  </p>
                ) : query ? (
                  <p role="status">正在搜索属性…</p>
                ) : null}
              </>
            ))}
        </>
      )}
    </section>
  );
}
