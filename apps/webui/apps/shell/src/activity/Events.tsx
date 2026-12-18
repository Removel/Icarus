import { ArrowLeft, ChevronDown, ChevronRight, RefreshCw } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { WorkspaceLink } from '@icarus/ui';
import { request, UnifiedError } from '../unifiedClient';
import { message, ReadStatus, time, useRead } from './activityRead';
import type { ServiceList } from './Services';

export const feedPath = '#/activity/feed';
export const sendPath = '#/activity/send';

const pageSize = 20;
const deliveryStatus: Record<string, string> = {
  pending: '待投递',
  delivered: '已投递',
  failed: '投递失败',
};
const processingStatus: Record<string, string> = {
  in_progress: '处理中',
  blocked: '处理阻塞',
  waiting_approval: '待审批',
  completed: '已完成',
};
const outcomes: Record<string, string> = {
  ignored: '已忽略',
  silent_noted: '已记录',
  replied: '已回复',
  failed: '处理失败',
  needs_user: '需要确认',
};
export const idPattern = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

function deliveryTone(value: string) {
  if (value === 'delivered') return 'a-pill-ok';
  if (value === 'failed') return 'a-pill-danger';
  return 'a-pill-muted';
}

function processingTone(value: string) {
  if (value === 'completed') return 'a-pill-ok';
  if (value === 'waiting_approval') return 'a-pill-warn';
  if (value === 'blocked') return 'a-pill-danger';
  return 'a-pill-info';
}

type EventDetail = {
  event: {
    event_id: string;
    source: string;
    sender: string;
    content: string;
    priority: string;
    occurred_at: string;
  };
  delivery_status: string;
  created_at: string;
  result?: {
    status: string;
    outcome?: string;
    summary?: string;
    draft_reply?: string;
    error?: string;
    session_id?: string;
    task_id?: string;
    approval_request?: {
      request_id: string;
      action: string;
      summary: string;
      draft_reply?: string;
    };
  } | null;
};
type EventList = { items: EventDetail[]; total: number };
function StatusSelect({
  label,
  options,
  value,
  set,
}: {
  label: string;
  options: Record<string, string>;
  value: string;
  set: (value: string) => void;
}) {
  return (
    <label>
      <span>{label}</span>
      <span className="a-select">
        <select value={value} onChange={(event) => set(event.target.value)}>
          <option value="">全部</option>
          {Object.entries(options).map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>
        <ChevronDown size={15} aria-hidden="true" />
      </span>
    </label>
  );
}

export function Feed({ initialSource = '' }: { initialSource?: string }) {
  const [page, setPage] = useState(1);
  const [source, setSource] = useState(initialSource);
  const [delivery, setDelivery] = useState('');
  const [status, setStatus] = useState('');
  const sources = useRead<ServiceList>('services');
  const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
  if (source) query.set('service_id', source);
  if (delivery) query.set('delivery_status', delivery);
  if (status) query.set('status', status);
  const list = useRead<EventList>('events', '?' + query);
  const hasFilter = Boolean(source || delivery || status);
  return (
    <>
      <div className="a-row">
        <h1>动态</h1>
        <button
          className="a-secondary"
          disabled={list.refreshing || sources.refreshing}
          onClick={() => {
            list.refresh();
            sources.refresh();
          }}
        >
          <RefreshCw
            size={15}
            className={list.refreshing || sources.refreshing ? 'spinning' : undefined}
            aria-hidden="true"
          />
          {list.refreshing || sources.refreshing ? '刷新中' : '刷新'}
        </button>
      </div>
      <div className="activity-controls">
        {sources.data?.items && (
          <StatusSelect
            label="来源服务"
            options={Object.fromEntries(
              sources.data.items.map((service) => [service.service_id, service.service_name]),
            )}
            value={source}
            set={(value) => {
              setSource(value);
              setPage(1);
            }}
          />
        )}
        <StatusSelect
          label="投递状态"
          options={deliveryStatus}
          value={delivery}
          set={(value) => {
            setDelivery(value);
            setPage(1);
          }}
        />
        <StatusSelect
          label="处理状态"
          options={processingStatus}
          value={status}
          set={(value) => {
            setStatus(value);
            setPage(1);
          }}
        />
      </div>
      {!list.data ? (
        <ReadStatus {...list} />
      ) : (
        <>
          <div className="activity-bar">
            <p role="status">
              共 {list.data.total} 条 · 第 {page} 页
            </p>
            {hasFilter && (
              <button
                className="a-secondary"
                onClick={() => {
                  setSource('');
                  setDelivery('');
                  setStatus('');
                  setPage(1);
                }}
              >
                清除筛选
              </button>
            )}
          </div>
          {!list.data.items.length && <p className="a-note">没有符合条件的事件。</p>}
          <ul className="activity-list">
            {list.data.items.map((item) => (
              <li key={item.event.event_id}>
                <WorkspaceLink
                  className="a-item activity-event-item"
                  href={feedPath + '?id=' + item.event.event_id}
                >
                  <span>
                    <strong>{item.event.content}</strong>
                    <small className="activity-meta">
                      <span className="activity-meta-source">{item.event.source}</span>
                      <span aria-hidden="true">·</span>
                      <span>{time(item.created_at)}</span>
                      <span className={`a-pill ${deliveryTone(item.delivery_status)}`}>
                        {deliveryStatus[item.delivery_status] ?? item.delivery_status}
                      </span>
                      {item.result && (
                        <span className={`a-pill ${processingTone(item.result.status)}`}>
                          {processingStatus[item.result.status] ?? item.result.status}
                        </span>
                      )}
                    </small>
                  </span>
                  <ChevronRight size={16} aria-hidden="true" />
                </WorkspaceLink>
              </li>
            ))}
          </ul>
          <div className="activity-pager">
            <button className="a-secondary" disabled={page === 1} onClick={() => setPage(page - 1)}>
              上一页
            </button>
            <button
              className="a-secondary"
              disabled={page * pageSize >= list.data.total}
              onClick={() => setPage(page + 1)}
            >
              下一页
            </button>
          </div>
        </>
      )}
    </>
  );
}

export function EventRecord({ id, queued }: { id: string; queued: boolean }) {
  const record = useRead<EventDetail>(`events/${id}`, '', 4000);
  const [deciding, setDeciding] = useState(false);
  const [feedback, setFeedback] = useState('');
  const [submitted, setSubmitted] = useState('');
  const [note, setNote] = useState({ requestId: '', text: '' });
  const result = record.data?.result;
  const approval = result?.approval_request;
  async function decide(decision: 'allow' | 'deny') {
    if (!approval || deciding) return;
    setDeciding(true);
    setFeedback('');
    try {
      await request(`events/${id}/approval`, AbortSignal.timeout(16000), {
        request_id: approval.request_id,
        decision,
        note: note.requestId === approval.request_id ? note.text.trim() || undefined : undefined,
      });
      setSubmitted(approval.request_id);
      setFeedback('已提交审批决定。');
    } catch (error) {
      setFeedback(message(error));
    } finally {
      setDeciding(false);
      record.refresh();
    }
  }
  return (
    <>
      <WorkspaceLink className="a-back-link" href={feedPath}>
        <ArrowLeft size={15} aria-hidden="true" />
        返回动态
      </WorkspaceLink>
      <div className="a-row activity-detail-head">
        <div>
          <h1>事件详情</h1>
          <p className="activity-id">{id}</p>
        </div>
        {record.data && (
          <div className="a-row-actions">
            <span className={`a-pill ${deliveryTone(record.data.delivery_status)}`}>
              {deliveryStatus[record.data.delivery_status] ?? record.data.delivery_status}
            </span>
            {result && (
              <span className={`a-pill ${processingTone(result.status)}`}>
                {processingStatus[result.status] ?? result.status}
              </span>
            )}
          </div>
        )}
      </div>
      {queued && (!record.data || record.data.delivery_status === 'pending') && (
        <p className="activity-status-banner" role="status">
          事件已入队，正在等待投递。
        </p>
      )}
      {!record.data ? (
        !(queued && record.error instanceof UnifiedError && record.error.code === 300001) && (
          <ReadStatus {...record} />
        )
      ) : (
        <>
          <section className="activity-card" aria-label="指令内容">
            <h2 className="activity-card-title">事件内容</h2>
            <p className="activity-content">{record.data.event.content}</p>
          </section>
          <dl className="activity-details">
            <dt>来源</dt>
            <dd>
              {record.data.event.source} · {record.data.event.sender}
            </dd>
            <dt>发生时间</dt>
            <dd>{time(record.data.event.occurred_at)}</dd>
            <dt>优先级</dt>
            <dd>
              <span
                className={`a-pill ${record.data.event.priority === 'urgent' ? 'a-pill-danger' : 'a-pill-muted'}`}
              >
                {record.data.event.priority === 'urgent' ? '紧急' : '普通'}
              </span>
            </dd>
            <dt>投递状态</dt>
            <dd>{deliveryStatus[record.data.delivery_status] ?? record.data.delivery_status}</dd>
            <dt>处理状态</dt>
            <dd>{result ? (processingStatus[result.status] ?? result.status) : '等待处理回报'}</dd>
            {result?.outcome && (
              <>
                <dt>处理结果</dt>
                <dd>{outcomes[result.outcome] ?? result.outcome}</dd>
              </>
            )}
            {result?.session_id && (
              <>
                <dt>会话 ID</dt>
                <dd className="activity-mono">{result.session_id}</dd>
              </>
            )}
            {result?.task_id && (
              <>
                <dt>任务 ID</dt>
                <dd className="activity-mono">{result.task_id}</dd>
              </>
            )}
          </dl>
          {result?.summary && (
            <section className="activity-card">
              <h2 className="activity-card-title">处理摘要</h2>
              <p className="activity-content">{result.summary}</p>
            </section>
          )}
          {result?.draft_reply && (
            <section className="activity-card">
              <h2 className="activity-card-title">回复草稿</h2>
              <p className="activity-content">{result.draft_reply}</p>
            </section>
          )}
          {result?.error && <p role="alert">{result.error}</p>}
          {result?.status === 'waiting_approval' && approval && (
            <section className="activity-approval" aria-label="审批">
              <div className="a-row">
                <h2>{approval.action}</h2>
                <span className="a-pill a-pill-warn">待审批</span>
              </div>
              <p>{approval.summary}</p>
              {approval.draft_reply && approval.draft_reply !== result.draft_reply && (
                <p className="activity-draft-box">{approval.draft_reply}</p>
              )}
              <label className="activity-note">
                审批备注（可选）
                <textarea
                  rows={2}
                  maxLength={1000}
                  placeholder="补充说明或审核意见…"
                  value={note.requestId === approval.request_id ? note.text : ''}
                  onChange={(event) =>
                    setNote({ requestId: approval.request_id, text: event.target.value })
                  }
                />
              </label>
              <div className="a-row-actions">
                <button
                  className="a-primary"
                  disabled={deciding || submitted === approval.request_id}
                  onClick={() => void decide('allow')}
                >
                  允许
                </button>
                <button
                  className="a-secondary"
                  disabled={deciding || submitted === approval.request_id}
                  onClick={() => void decide('deny')}
                >
                  拒绝
                </button>
              </div>
            </section>
          )}
        </>
      )}
      {feedback && (
        <p className="activity-status-banner" role="status">
          {feedback}
        </p>
      )}
    </>
  );
}

export function SubmitEvent({ onQueued }: { onQueued: (id: string) => void }) {
  const [content, setContent] = useState('');
  const [priority, setPriority] = useState('normal');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !content.trim()) return;
    setBusy(true);
    setError('');
    try {
      const result = await request('events', AbortSignal.timeout(16000), { content, priority });
      if (
        !result ||
        typeof result !== 'object' ||
        !('event_id' in result) ||
        typeof result.event_id !== 'string' ||
        !idPattern.test(result.event_id)
      )
        throw new Error('Invalid event ID');
      onQueued(result.event_id);
    } catch (cause) {
      setError(
        cause instanceof UnifiedError && cause.code !== -1
          ? cause.message
          : '入队结果未确认，请先在动态中核对再重试。',
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <h1>发送指令</h1>
      <p className="a-subtitle">将异步指令提交至后台队列，提交后可实时追踪投递与处理状态。</p>
      <form className="activity-form activity-card" onSubmit={submit}>
        <label>
          指令内容
          <textarea
            required
            maxLength={3000}
            rows={5}
            placeholder="输入要交给后台处理的指令内容…"
            value={content}
            onChange={(event) => setContent(event.target.value)}
          />
        </label>
        <div className="activity-form-footer">
          <label className="activity-priority-field">
            优先级
            <span className="a-select">
              <select value={priority} onChange={(event) => setPriority(event.target.value)}>
                <option value="normal">普通</option>
                <option value="urgent">紧急</option>
              </select>
              <ChevronDown size={15} aria-hidden="true" />
            </span>
          </label>
          <button className="a-primary" disabled={busy || !content.trim()}>
            {busy ? '正在提交…' : '发送'}
          </button>
        </div>
      </form>
      {error && <p role="alert">{error}</p>}
    </>
  );
}
