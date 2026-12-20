import { useEffect, useRef, useState } from 'react';
import { Loader2, RefreshCw } from 'lucide-react';
import { navigate, WorkspaceLink } from '@icarus/ui';
import type { MemoryReader, MemoryWriter, Row } from './ServiceMemories';
import { trashPath } from './navigation';

const kinds = { event: '事件', rule: '规则', entity: '实体或属性', knowledge: '知识' };
const tiers = { short: '短期', mid: '中期', long: '长期' };
type TrashRow =
  | Pick<Row, 'id' | 'kind' | 'tier' | 'source'>
  | {
      id: string;
      name: string;
      description: string;
    };
type TrashPage = { items: TrashRow[]; total: number; limit: number; writable: boolean };
type Change = {
  outcome?: string;
  cascaded?: string[];
  broken?: { id: string; from: string; to: string; description: string }[];
};

export function DeleteMemory({
  row,
  write,
  cancel,
}: {
  row: Row;
  write: MemoryWriter;
  cancel: () => void;
}) {
  const [result, setResult] = useState<Change>();
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const blocked = !!result && result.outcome !== 'rejected';
  async function remove() {
    if (pending.current || blocked) return;
    pending.current = true;
    setBusy(true);
    try {
      const change = await write({ kind: 'memory-lifecycle', action: 'delete', id: row.id });
      setResult((change as Change | null) ?? { outcome: 'unknown' });
    } catch {
      setResult({ outcome: 'unknown' });
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  if (result?.outcome === 'saved')
    return (
      <div className="a-memory-scroll">
        <div className="a-note">
          <p role="status">已移至回收站，共解除 {result.cascaded?.length ?? 0} 条直连关系。</p>
          <WorkspaceLink className="a-secondary" href={trashPath}>
            打开回收站
          </WorkspaceLink>
        </div>
        {!!result.cascaded?.length && (
          <details className="a-trash-details">
            <summary>查看解除的关系 ID</summary>
            <ul className="a-attr-list">
              {result.cascaded.map((id) => (
                <li className="a-attr-row" key={id}>
                  <code className="a-mono-id">{id}</code>
                </li>
              ))}
            </ul>
          </details>
        )}
        {!!result.broken?.length && (
          <section className="a-service-section" aria-label="断开的演化关系">
            <h3>断开的演化关系</h3>
            <ul className="a-attr-list">
              {result.broken.map((edge) => (
                <li className="a-attr-row" key={edge.id}>
                  <span className="a-attr-copy">
                    <code className="a-mono-id">{edge.from}</code>
                    <span className="a-edge-arrow" aria-hidden>
                      →
                    </span>
                    <code className="a-mono-id">{edge.to}</code>
                    {edge.description && <small className="a-edge-desc">{edge.description}</small>}
                  </span>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    );
  const title = row.title || Array.from(row.text).slice(0, 64).join('');
  return (
    <div className="a-memory-scroll">
      <div className="a-confirm-inline">
        <h3>移至回收站</h3>
        <p>
          将「{title}
          」移至回收站？直连关系会一并解除，对端记忆会保留。恢复记忆后，已解除的关系仍需重新建立。
        </p>
        {result && (
          <p role="alert">
            {result.outcome === 'rejected'
              ? '删除请求未执行，请检查权限后重试。'
              : result.outcome === 'graph'
                ? '数据库已将该记忆移至回收站，图同步未确认。请到回收站核对。'
                : '删除结果未确认，请到回收站核对。'}
          </p>
        )}
        <div className="a-row-actions">
          {blocked ? (
            <WorkspaceLink className="a-secondary" href={trashPath}>
              打开回收站
            </WorkspaceLink>
          ) : (
            <>
              <button className="a-secondary" disabled={busy} onClick={cancel}>
                取消删除
              </button>
              <button
                className="a-primary a-btn-danger"
                disabled={busy}
                onClick={() => void remove()}
              >
                {busy ? '正在删除…' : '确认移至回收站'}
              </button>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

export default function ServiceTrash({
  page,
  topics,
  refreshTopics,
  read,
  write,
}: {
  page: string;
  topics: boolean;
  refreshTopics: () => void;
  read: MemoryReader;
  write: MemoryWriter;
}) {
  const requestKey = `${topics ? 'topics' : 'memories'}:${page}`;
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{ key?: string; data?: TrashPage; error?: string }>({});
  const [refreshing, setRefreshing] = useState(false);
  const [restoreId, setRestoreId] = useState<string>();
  const [chosen, setChosen] = useState<string[]>([]);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [notice, setNotice] = useState('');
  const [failure, setFailure] = useState('');
  const [busy, setBusy] = useState(false);
  const [blocked, setBlocked] = useState<string[]>([]);
  const pending = useRef(false);
  const label = topics ? '主题' : '记忆';
  const listPath = `${trashPath}?${topics ? 'section=topics&' : ''}page=`;

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    Promise.resolve()
      .then(() => {
        signal.throwIfAborted();
        return read(
          new URLSearchParams({ status: 'deleted', page, ...(topics && { section: 'topics' }) }),
          signal,
        );
      })
      .then((value) => {
        const data = value as TrashPage | null;
        if (
          !data ||
          !Array.isArray(data.items) ||
          !Number.isSafeInteger(data.total) ||
          !Number.isSafeInteger(data.limit) ||
          data.limit < 1
        )
          throw new Error('回收站返回的数据格式不正确。');
        if (!signal.aborted) {
          setResult({ key: requestKey, data });
          setRefreshing(false);
        }
      })
      .catch((error) => {
        if (!signal.aborted) {
          setResult((prev) => ({
            key: requestKey,
            data: prev.key === requestKey ? prev.data : undefined,
            error:
              error instanceof Error && !(error instanceof TypeError)
                ? error.message
                : '暂时无法读取回收站。',
          }));
          setRefreshing(false);
        }
      });
    return () => controller.abort();
  }, [read, page, attempt, topics, requestKey]);

  function refresh() {
    setRestoreId(undefined);
    setChosen([]);
    setConfirmDelete(false);
    setRefreshing(true);
    setAttempt((value) => value + 1);
  }
  async function change(id?: string) {
    const ids = id ? [id] : chosen;
    if (pending.current || !ids.length || ids.some((key) => blocked.includes(key))) return;
    pending.current = true;
    setBusy(true);
    setNotice('');
    setFailure('');
    let response: { outcome?: string; code?: number } | undefined;
    try {
      response = (await write({
        kind: topics ? 'topic-trash' : 'memory-lifecycle',
        ...(id ? { action: 'restore', id } : { action: 'hard-delete', ids }),
        page,
      })) as { outcome?: string; code?: number } | undefined;
    } catch {
      response = undefined;
    }
    const action = id ? '恢复' : '永久删除';
    if (response?.outcome === 'saved')
      setNotice(
        id ? `${label}已恢复为活跃，原有关系保持解除。` : `已永久删除 ${ids.length} 条${label}。`,
      );
    else if (response?.outcome === 'rejected')
      setFailure(
        response.code === 100005 && topics
          ? '已有同名活跃主题。请先处理重名，再恢复该主题。'
          : `${action}请求未执行。请核对当前列表和权限。`,
      );
    else {
      setBlocked((previous) => [...previous, ...ids]);
      setFailure(
        response?.outcome === 'graph'
          ? `数据库已完成${action}，图同步未确认。`
          : `${action}结果未确认。请在服务端核对。`,
      );
    }
    pending.current = false;
    setBusy(false);
    if (topics && id) refreshTopics();
    refresh();
  }

  const { data, error } = result.key === requestKey ? result : {};
  const current = Number(page);
  return (
    <>
      <div className="a-row">
        <h1>回收站</h1>
        <button
          className="a-secondary"
          disabled={busy || refreshing || (!data && !error)}
          onClick={refresh}
        >
          <RefreshCw className={refreshing ? 'spinning' : undefined} aria-hidden />
          刷新
        </button>
      </div>
      <div className="a-tabs" aria-label="回收站类别">
        <button aria-pressed={!topics} disabled={busy} onClick={() => navigate(trashPath)}>
          记忆
        </button>
        <button
          aria-pressed={topics}
          disabled={busy}
          onClick={() => navigate(`${trashPath}?section=topics`)}
        >
          主题
        </button>
      </div>
      <p className="a-hint">
        {topics
          ? '恢复主题后，原有关联需手动重建。'
          : '已删除的记忆仅保留基础元信息。恢复后可查看正文，原有关系需手动重建。'}
      </p>
      {notice && <p role="status">{notice}</p>}
      {failure && <p role="alert">{failure}</p>}
      {error ? (
        <div className="a-note">
          <p role="alert">{error}</p>
          <button className="a-secondary" onClick={refresh}>
            重新读取回收站
          </button>
        </div>
      ) : !data ? (
        <p className="a-inline-loading" role="status">
          <Loader2 className="spinning" aria-hidden />
          正在读取回收站…
        </p>
      ) : (
        <>
          <div className="a-row a-service-bar">
            <small role="status">
              共 {data.total} 条 · 第 {current} 页
            </small>
            <div className="a-service-pagination">
              <button
                className="a-secondary"
                disabled={busy || current <= 1}
                onClick={() => navigate(`${listPath}${current - 1}`)}
              >
                上一页
              </button>
              <button
                className="a-secondary"
                disabled={busy || current * data.limit >= data.total}
                onClick={() => navigate(`${listPath}${current + 1}`)}
              >
                下一页
              </button>
            </div>
          </div>
          {!data.items.length && (
            <p className="a-note">{data.total ? '本页已无记录。' : '回收站为空。'}</p>
          )}
          {data.writable &&
            !!chosen.length &&
            (confirmDelete ? (
              <section className="a-confirm-inline" aria-label="确认永久删除">
                <p>
                  永久删除选中的 {chosen.length} 条{label}和直连关系？此操作无法撤销。
                </p>
                <ul className="a-attr-list">
                  {data.items
                    .filter((row) => chosen.includes(row.id))
                    .map((row) => (
                      <li key={row.id}>
                        {'name' in row ? `${row.name} · ` : `${kinds[row.kind]} · `}
                        <code>{row.id}</code>
                      </li>
                    ))}
                </ul>
                <div className="a-row-actions">
                  <button
                    className="a-primary a-btn-danger"
                    disabled={busy}
                    onClick={() => void change()}
                  >
                    确认永久删除
                  </button>
                  <button
                    className="a-secondary"
                    disabled={busy}
                    onClick={() => setConfirmDelete(false)}
                  >
                    取消永久删除
                  </button>
                </div>
              </section>
            ) : (
              <button
                className="a-secondary"
                disabled={busy || Boolean(restoreId)}
                onClick={() => setConfirmDelete(true)}
              >
                永久删除所选（{chosen.length}）
              </button>
            ))}
          <ul className="a-attr-list">
            {data.items.map((row) => (
              <li className="a-attr-row" key={row.id}>
                {data.writable && (
                  <input
                    type="checkbox"
                    aria-label={`选择${label} ${'name' in row ? row.name + ' ' : ''}${row.id}`}
                    checked={chosen.includes(row.id)}
                    disabled={
                      busy || blocked.includes(row.id) || confirmDelete || Boolean(restoreId)
                    }
                    onChange={(event) =>
                      setChosen(
                        event.currentTarget.checked
                          ? [...chosen, row.id]
                          : chosen.filter((id) => id !== row.id),
                      )
                    }
                  />
                )}
                <div className="a-attr-copy a-trash-copy">
                  <div className="a-trash-head">
                    {'name' in row ? (
                      <>
                        <strong>{row.name}</strong>
                        {row.description && <small>{row.description}</small>}
                      </>
                    ) : (
                      <>
                        <strong>{kinds[row.kind]}</strong>
                        <span className="a-pill a-pill-muted">{tiers[row.tier]}</span>
                        <small>{row.source || '来源未提供'}</small>
                      </>
                    )}
                  </div>
                  <code className="a-mono-id">{row.id}</code>
                </div>
                {data.writable &&
                  (restoreId === row.id ? (
                    <div className="a-row-actions">
                      <button
                        className="a-primary"
                        disabled={busy}
                        onClick={() => void change(row.id)}
                      >
                        {busy ? '正在恢复…' : '确认恢复为活跃'}
                      </button>
                      <button
                        className="a-secondary"
                        disabled={busy}
                        onClick={() => setRestoreId(undefined)}
                      >
                        取消恢复
                      </button>
                    </div>
                  ) : (
                    <button
                      className="a-secondary"
                      disabled={
                        busy || blocked.includes(row.id) || confirmDelete || Boolean(restoreId)
                      }
                      onClick={() => setRestoreId(row.id)}
                    >
                      恢复{label}
                    </button>
                  ))}
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}
