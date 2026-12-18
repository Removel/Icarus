import { RpcError, type RuntimeUpdate } from '@icarus/ui/gateway';
import type { ImageResource } from './imageResources';
import type { RequestOptions } from './webSearch';

export { AgentAccessError, Gateway, RpcError, accountChanged } from '@icarus/ui/gateway';
export type { RuntimeUpdate, Session, SessionStatus, History } from '@icarus/ui/gateway';

export type EventRequest = (
  path: 'events' | `events/${string}`,
  signal: AbortSignal,
  body?: object,
) => Promise<unknown>;

export type ChatPriority = 'urgent' | 'normal';
type ChatEvent = {
  priority: ChatPriority;
  workspace_key: string;
  session_id: string;
  submission_id: string;
  content: string;
  resources?: ImageResource[];
  request_options: RequestOptions;
};
type TaskReceipt = { task_id: string; completed?: boolean };

// POST confirms only queueing. Prefer the subscribed session's user.message;
// query the event only until we know its task or a definitive delivery failure.
export function submitChatEvent(request: EventRequest, input: ChatEvent, queued: () => void) {
  const controller = new AbortController();
  const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(90000)]);
  let confirm: (receipt: TaskReceipt) => void;
  const live = new Promise<TaskReceipt>((resolve, reject) => {
    confirm = resolve;
    // Also interrupt the gap between polls before the connection is replaced.
    signal.addEventListener('abort', () => reject(signal.reason), { once: true });
  });

  async function deliver(): Promise<TaskReceipt> {
    const ack = await request('events', AbortSignal.any([signal, AbortSignal.timeout(16000)]), {
      kind: 'chat',
      ...input,
    }).catch((error) => {
      if (error.code === -2 || (error.code >= 100000 && error.code < 900000))
        throw new RpcError(error.message);
      throw error;
    });
    signal.throwIfAborted();
    if (
      !ack ||
      typeof ack !== 'object' ||
      !('event_id' in ack) ||
      typeof ack.event_id !== 'string' ||
      !/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(ack.event_id)
    )
      throw new Error('事件回执无效');
    const eventId = ack.event_id;
    queued();
    for (let delay = 150; ; delay = Math.min(delay * 2, 2000)) {
      await new Promise((resolve) => setTimeout(resolve, delay));
      signal.throwIfAborted();
      const detail = (await request(`events/${eventId}`, signal).catch((error) => {
        if (error.code === 300001) return null;
        throw error;
      })) as {
        delivery_status: string;
        event: {
          event_id: string;
          session_id: string;
          submission_id: string;
          workspace_key: string;
        };
        result?: { status: string; task_id?: string; session_id?: string };
      } | null;
      if (!detail) continue;
      const { event, result } = detail;
      if (
        event.event_id !== eventId ||
        event.session_id !== input.session_id ||
        event.submission_id !== input.submission_id ||
        event.workspace_key !== input.workspace_key
      )
        throw new Error('事件与当前提交不匹配');
      if (detail.delivery_status === 'failed')
        throw new RpcError('消息投递失败，请检查 Agent 服务状态。');
      if (result?.task_id && result.session_id === input.session_id)
        return { task_id: result.task_id, completed: result.status === 'completed' };
      if (result?.status === 'completed')
        throw new RpcError('Agent 未能创建任务，请核对工作区和会话。');
    }
  }

  return {
    receipt: Promise.race([live, deliver()]).finally(() => controller.abort()),
    abort: () => controller.abort(),
    receive(update: RuntimeUpdate) {
      if (
        update.type === 'user.message' &&
        update.task_id &&
        update.workspace_key === input.workspace_key &&
        update.session_id === input.session_id &&
        update.payload.submission_id === input.submission_id
      )
        confirm({ task_id: update.task_id });
    },
  };
}
