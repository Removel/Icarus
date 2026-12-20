import { useState, type FormEvent } from 'react';
import { ChevronRight, FolderOpen, Loader2, Network, Plus, RefreshCw } from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import { graphLink } from './ServiceGraph';
import { topicsPath, topicName, topicLink, trashPath } from './navigation';
import type { MemoryWriter } from './ServiceMemories';
import type { Topic, TopicDirectory } from './TopicSidebar';

export default function ServiceTopics({
  page,
  creating,
  directory,
  write,
}: {
  page: string;
  creating: boolean;
  directory: TopicDirectory;
  write: MemoryWriter;
}) {
  const { data: topics, error, refreshing } = directory;
  const [editor, setEditor] = useState<
    { action: 'create' | 'edit' | 'delete'; topic?: Topic } | undefined
  >(creating ? { action: 'create' } : undefined);
  const [saveError, setSaveError] = useState('');
  const [uncertain, setUncertain] = useState(false);
  const [busy, setBusy] = useState(false);
  const current = Number(page);
  function reload() {
    setEditor(undefined);
    setSaveError('');
    setUncertain(false);
    directory.reload();
  }
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editor || busy || uncertain) return;
    const form = new FormData(event.currentTarget);
    const { action, topic } = editor;
    const name = String(form.get('name') ?? '').trim();
    const description = String(form.get('description') ?? '').trim();
    const fields = {
      ...(action === 'create' || (action === 'edit' && name !== topic?.name) ? { name } : {}),
      ...(action === 'create' || (action === 'edit' && description !== topic?.description)
        ? { description }
        : {}),
    };
    if (action === 'edit' && !Object.keys(fields).length) {
      setEditor(undefined);
      setSaveError('');
      return;
    }
    if (fields.description === '') {
      setSaveError('请填写主题说明。');
      return;
    }
    setBusy(true);
    setSaveError('');
    try {
      const outcome = (await write({
        kind: 'topic',
        action,
        ...(topic && { id: topic.id }),
        ...fields,
      })) as { outcome?: string; code?: number } | undefined;
      if (outcome?.outcome === 'saved') {
        reload();
        return;
      }
      const rejected = outcome?.outcome === 'rejected';
      setUncertain(!rejected);
      setSaveError(
        rejected
          ? outcome.code === 100005
            ? '已有同名主题。'
            : '主题操作被拒绝，请检查输入和权限。'
          : '主题操作结果未确认，请刷新列表核对。',
      );
    } catch {
      setUncertain(true);
      setSaveError('主题操作结果未确认，请刷新列表核对。');
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <div className="a-row">
        <h1>主题</h1>
        <div className="a-row-actions">
          {topics?.writable && !editor && (
            <button className="a-primary" onClick={() => setEditor({ action: 'create' })}>
              <Plus size={15} aria-hidden />
              新建主题
            </button>
          )}
          <WorkspaceLink className="a-secondary" href={`${trashPath}?section=topics`}>
            主题回收站
          </WorkspaceLink>
          <button className="a-secondary" onClick={reload} disabled={busy || refreshing}>
            <RefreshCw size={15} className={refreshing ? 'spinning' : undefined} aria-hidden />
            {refreshing ? '刷新中' : '刷新'}
          </button>
        </div>
      </div>
      {topics?.writable && editor && (
        <form className="a-confirm-inline" onSubmit={save}>
          {editor.action === 'delete' ? (
            <p>删除「{editor.topic?.name}」？主题关联会解除，主题里的记忆会保留。</p>
          ) : (
            <div className="a-topic-fields">
              <label>
                主题名称
                <input
                  name="name"
                  required
                  defaultValue={editor.topic?.name}
                  disabled={busy || uncertain}
                />
              </label>
              <label>
                主题说明
                <textarea
                  name="description"
                  required={editor.action === 'create'}
                  defaultValue={editor.topic?.description}
                  disabled={busy || uncertain}
                />
              </label>
            </div>
          )}
          {saveError && <p role="alert">{saveError}</p>}
          <div className="a-row-actions">
            {uncertain ? (
              <button className="a-secondary" type="button" onClick={reload}>
                刷新核对
              </button>
            ) : (
              <>
                <button className="a-primary" disabled={busy}>
                  {editor.action === 'delete' ? '确认删除主题' : '保存主题'}
                </button>
                <button
                  className="a-secondary"
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    setEditor(undefined);
                    setSaveError('');
                  }}
                >
                  取消
                </button>
              </>
            )}
          </div>
        </form>
      )}
      {error ? (
        <div className="a-note">
          <p role="alert">{error}</p>
          <button className="a-secondary" onClick={reload}>
            重新加载
          </button>
        </div>
      ) : !topics ? (
        <div className="a-inline-loading" role="status">
          <Loader2 size={18} className="spinning" aria-hidden />
          <span>正在读取主题…</span>
        </div>
      ) : (
        <>
          <div className="a-row a-service-bar">
            <small role="status">
              共 {topics.total} 个主题 · 第 {current} 页
            </small>
            {(current > 1 || current * topics.limit < topics.total) && (
              <div className="a-service-pagination">
                {current > 1 && (
                  <WorkspaceLink className="a-secondary" href={`${topicsPath}?page=${current - 1}`}>
                    上一页
                  </WorkspaceLink>
                )}
                {current * topics.limit < topics.total && (
                  <WorkspaceLink className="a-secondary" href={`${topicsPath}?page=${current + 1}`}>
                    下一页
                  </WorkspaceLink>
                )}
              </div>
            )}
          </div>
          {!topics.items.length && <p className="a-note">暂无可浏览的主题。</p>}
          {topics.items.map((topic) => (
            <div key={topic.id} className="a-topic-row">
              <WorkspaceLink href={topicLink(topic.id)} className="a-item">
                <FolderOpen aria-hidden />
                <span className="a-memory-copy">
                  <strong>{topicName(topic.name)}</strong>
                  {topic.description && <span className="a-summary">{topic.description}</span>}
                </span>
                <ChevronRight aria-hidden />
              </WorkspaceLink>
              <div className="a-row-actions">
                <WorkspaceLink
                  className="a-secondary"
                  title={`查看主题图谱：${topicName(topic.name)}`}
                  href={graphLink(topic.id, 'channel') + '&category=membership'}
                >
                  <Network size={16} />
                </WorkspaceLink>
                {topics.writable && (
                  <>
                    <button
                      className="a-secondary"
                      disabled={!!editor}
                      onClick={() => setEditor({ action: 'edit', topic })}
                    >
                      编辑主题
                    </button>
                    <button
                      className="a-secondary"
                      disabled={!!editor}
                      onClick={() => setEditor({ action: 'delete', topic })}
                    >
                      删除主题
                    </button>
                  </>
                )}
              </div>
            </div>
          ))}
        </>
      )}
    </>
  );
}
