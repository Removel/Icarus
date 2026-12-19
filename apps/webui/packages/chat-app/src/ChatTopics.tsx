import { useEffect, useState } from 'react';
import { ArrowLeft, Check, ChevronRight, FolderOpen, MessageSquare, Plus, X } from 'lucide-react';
import ChatDialog from './ChatDialog';
import { titleOf } from './DswSidebar';
import { sortSessions } from './sessionActivity';
import type useChatSession from './useChatSession';
import './chat-topics.css';

type Topic = { id: string; name: string; description: string };
type TopicPage = { items: Topic[]; total: number; limit: number };
export type TopicReader = (params: URLSearchParams, signal: AbortSignal) => Promise<unknown>;
type Mode = 'browse' | 'select';
const personal = { id: '', name: '未分类', description: '使用默认个人记忆' };
const unavailable = { id: 'unavailable', name: '主题不可用', description: '原主题已删除或停用' };

async function readAll(read: TopicReader, signal: AbortSignal) {
  const topics: Topic[] = [];
  for (let page = 1; ; page++) {
    const params = new URLSearchParams({ section: 'topics', page: String(page) });
    const data = (await read(params, signal)) as TopicPage;
    signal.throwIfAborted();
    topics.push(...data.items);
    if (!data.items.length || page * data.limit >= data.total) break;
  }
  // Personal channels are selected by the Agent, not by their internal owner hash.
  return topics.filter((topic) => !/^personal-[a-f0-9]{32}$/.test(topic.name));
}

export function useTopics(
  read: TopicReader,
  id: string | null,
  active: boolean,
  mode: Mode | null,
) {
  const [items, setItems] = useState<Topic[]>();
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const needed = Boolean(id || mode);
  useEffect(() => {
    if (!active) {
      setItems(undefined);
      setError('');
      return;
    }
    if (!needed) return;
    const controller = new AbortController();
    setLoading(true);
    setError('');
    readAll(read, controller.signal).then(
      (rows) => {
        if (!controller.signal.aborted) {
          setItems(rows);
          setLoading(false);
        }
      },
      (err) => {
        if (!controller.signal.aborted) {
          setError(err instanceof Error ? err.message : '暂时无法读取主题。');
          setLoading(false);
        }
      },
    );
    return () => controller.abort();
  }, [read, active, needed, mode, attempt]);
  const current = items?.find((item) => item.id === id);
  const name = !id
    ? personal.name
    : (current?.name ??
      (error ? '主题读取失败' : !items || loading ? '读取主题中' : unavailable.name));
  return { items: items ?? [], name, loading, error, retry: () => setAttempt((n) => n + 1) };
}

export default function ChatTopics({
  chat,
  topics,
  mode,
  close,
  manage,
  onNewChat,
}: {
  chat: ReturnType<typeof useChatSession>;
  topics: ReturnType<typeof useTopics>;
  mode: Mode;
  close: () => void;
  manage: () => void;
  onNewChat: (id: string | null) => void;
}) {
  const [selected, setSelected] = useState<Topic>();
  const [error, setError] = useState('');
  const picking = mode === 'select';
  const label = picking ? '选择会话主题' : '按主题浏览';
  const rows = [personal, ...topics.items];
  const groups = new Map(rows.map((item) => [item.id, [] as typeof chat.sessions]));
  const missing: typeof chat.sessions = [];
  for (const session of sortSessions(chat.sessions)) {
    (groups.get(session.channel_id ?? '') ?? missing).push(session);
  }
  if (missing.length && !picking) {
    rows.push(unavailable);
    groups.set(unavailable.id, missing);
  }
  const sessions = selected && groups.get(selected.id);

  async function choose(topic: Topic) {
    if (!picking) {
      setSelected(topic);
      return;
    }
    setError('');
    try {
      await chat.setChannel(topic.id || null);
      close();
    } catch (err) {
      setError(err instanceof Error ? err.message : '未能更新会话主题。');
    }
  }

  return (
    <ChatDialog open label={label} search onClose={close} className="chat-topics">
      <div className="search-dialog">
        <header>
          {selected && (
            <button
              aria-label="返回主题列表"
              className="icon-btn"
              onClick={() => setSelected(undefined)}
            >
              <ArrowLeft size={18} />
            </button>
          )}
          <h2>{selected?.name ?? label}</h2>
          <button aria-label="关闭主题" className="icon-btn" onClick={close}>
            <X size={18} />
          </button>
        </header>
        {picking && (
          <p className="topic-tip">
            同一主题的会话共享记忆。切换只影响后续记忆的读取和写入，不会搬移已有内容。
          </p>
        )}
        <div className="search-results">
          {!chat.connected ? (
            <p role="status" className="search-empty">
              请先登录并连接工作区。
            </p>
          ) : topics.error ? (
            <p className="search-empty" role="alert">
              {topics.error}{' '}
              <button className="mini-btn" onClick={topics.retry}>
                重试
              </button>
            </p>
          ) : topics.loading ? (
            <p role="status" className="search-empty">
              正在读取主题…
            </p>
          ) : selected ? (
            sessions?.length ? (
              sessions.map((session) => (
                <button
                  key={session.session_id}
                  className="search-result"
                  aria-label={titleOf(session)}
                  aria-current={session.session_id === chat.sessionId ? 'page' : undefined}
                  onClick={() => {
                    close();
                    chat.go({ workspace: chat.workspace, session: session.session_id });
                  }}
                >
                  <MessageSquare size={17} />
                  <span className="search-result-copy">
                    <strong>{titleOf(session)}</strong>
                    {session.channel_locked ? (
                      <span>主动事件 · 主题只读</span>
                    ) : (
                      session.title && <span>{session.first_user_input}</span>
                    )}
                  </span>
                  {session.session_id === chat.sessionId && <Check size={16} />}
                </button>
              ))
            ) : (
              <p className="search-empty">当前工作区还没有这个主题的会话。</p>
            )
          ) : (
            <>
              {rows.map((topic) => {
                const checked = picking && (chat.channelId ?? '') === topic.id;
                return (
                  <button
                    className="search-result"
                    key={topic.id}
                    aria-label={topic.name}
                    aria-pressed={picking ? checked : undefined}
                    disabled={picking && !chat.canSetChannel}
                    onClick={() => void choose(topic)}
                  >
                    <FolderOpen size={18} />
                    <span className="search-result-copy">
                      <strong>{topic.name}</strong>
                      {topic.description && <span>{topic.description}</span>}
                    </span>
                    {picking ? (
                      checked && <Check size={18} />
                    ) : (
                      <>
                        <span className="topic-count">{groups.get(topic.id)?.length}</span>
                        <ChevronRight size={16} />
                      </>
                    )}
                  </button>
                );
              })}
              {!topics.items.length && (
                <p className="search-empty">还没有自定义主题。可在「记忆」中新建主题。</p>
              )}
            </>
          )}
        </div>
        {error && (
          <p role="alert" className="topic-error">
            {error}
          </p>
        )}
        <footer>
          <button
            onClick={() => {
              close();
              manage();
            }}
          >
            管理主题
          </button>
          {selected && selected.id !== unavailable.id && (
            <button
              className="btn btn-primary"
              disabled={chat.busy || chat.submitting}
              onClick={() => {
                close();
                onNewChat(selected.id || null);
              }}
            >
              <Plus size={15} />
              在此主题新建会话
            </button>
          )}
        </footer>
      </div>
    </ChatDialog>
  );
}
