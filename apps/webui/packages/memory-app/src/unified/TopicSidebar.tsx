import { useEffect, useState } from 'react';
import { ChevronDown, FolderOpen, Hash, Plus } from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import { memoryLinks, topicLink, topicName, topicsPath } from './navigation';
import type { MemoryReader } from './ServiceMemories';

export type Topic = { id: string; name: string; description: string };
type TopicPage = { items: Topic[]; total: number; limit: number; writable: boolean };
export type TopicDirectory = ReturnType<typeof useTopicDirectory>;

// The sidebar and topic manager share the visible page. Only look further for a
// deep-linked topic; opening the library must not download the entire directory.
export function useTopicDirectory(read: MemoryReader, page: string, current: string | null) {
  const [result, setResult] = useState<{
    page: string;
    data?: TopicPage;
    error?: string;
    selected?: Topic;
  }>();
  const [refreshing, setRefreshing] = useState(true);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    async function loadPage(num: string) {
      signal.throwIfAborted();
      const data = (await read(
        new URLSearchParams({ section: 'topics', page: num }),
        signal,
      )) as TopicPage;
      signal.throwIfAborted();
      if (!Array.isArray(data.items) || !Number.isSafeInteger(data.total) || !(data.limit > 0))
        throw Error('主题响应格式不正确。');
      return data;
    }
    setRefreshing(true);
    void Promise.resolve()
      .then(async () => {
        const data = await loadPage(page);
        let selected = data.items.find((item) => item.id === current);
        for (let n = 2; current && !selected && (n - 1) * data.limit < data.total; n++) {
          const next = await loadPage(String(n));
          selected = next.items.find((item) => item.id === current);
          if (!next.items.length) break;
        }
        if (!signal.aborted) setResult({ page, data, selected });
      })
      .catch((error: unknown) => {
        if (!signal.aborted)
          setResult({ page, error: error instanceof Error ? error.message : '无法读取主题。' });
      })
      .finally(() => {
        if (!signal.aborted) setRefreshing(false);
      });
    return () => controller.abort();
  }, [read, page, current, revision]);
  const state = result?.page === page ? result : undefined;
  return { ...state, refreshing, reload: () => setRevision((n) => n + 1) };
}

export default function TopicSidebar({
  directory,
  current,
  section,
  close,
}: {
  directory: TopicDirectory;
  current: string | null;
  section: string;
  close: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const { data, error, selected } = directory;
  const topics = data?.items ?? [];
  const visible = topics.filter((t, index) => expanded || index < 6 || t.id === current);
  if (selected && selected.id === current && !visible.some((t) => t.id === current))
    visible.push(selected);
  const link = (key: string) => {
    const item = memoryLinks.find((x) => x.key === key)!;
    return (
      <WorkspaceLink href={item.href} current={!current && section === key} onFollow={close}>
        <item.icon size={18} />
        {item.name}
      </WorkspaceLink>
    );
  };
  return (
    <div className="library-nav">
      {link('all')}
      <div className="library-topics-heading">
        <WorkspaceLink
          href={topicsPath}
          current={!current && section === 'topics'}
          onFollow={close}
        >
          <FolderOpen size={18} />
          主题
        </WorkspaceLink>
        {data?.writable && (current || section !== 'topics') && (
          <WorkspaceLink href={`${topicsPath}?create=1`} title="新建主题" onFollow={close}>
            <Plus size={16} />
          </WorkspaceLink>
        )}
      </div>
      <div className="library-topics-list">
        {visible.map((t) => (
          <WorkspaceLink
            key={t.id}
            href={topicLink(t.id)}
            current={current === t.id}
            onFollow={close}
          >
            <Hash size={14} aria-hidden />
            <span title={topicName(t.name)}>{topicName(t.name)}</span>
          </WorkspaceLink>
        ))}
        {data &&
        data.total > data.limit &&
        section !== 'trash' &&
        (current || section !== 'topics') ? (
          <WorkspaceLink href={topicsPath} onFollow={close}>
            <FolderOpen size={14} /> 全部 {data.total} 个主题
          </WorkspaceLink>
        ) : (
          topics.length > 6 && (
            <button aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
              <ChevronDown size={14} />
              {expanded ? '收起' : `展开 ${topics.length} 个主题`}
            </button>
          )
        )}
        {error && <button onClick={directory.reload}>重新加载主题</button>}
      </div>
      <div className="library-storage">
        {link('archived')}
        {link('trash')}
      </div>
    </div>
  );
}
