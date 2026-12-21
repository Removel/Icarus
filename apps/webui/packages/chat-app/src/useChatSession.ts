import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { navigate, useUnsavedChanges } from '@icarus/ui';
import {
  AgentAccessError,
  Gateway,
  RpcError,
  accountChanged,
  submitChatEvent,
  type ChatPriority,
  type EventRequest,
  type History,
  type Session,
  type SessionStatus,
  type RuntimeUpdate,
} from './gateway';
import { applyUpdate, emptyTranscript } from './updates';
import useChatPreference from './useChatPreference';
import useWorkspaceHistory from './useWorkspaceHistory';
import { localClock, searchPreference, type RequestOptions } from './webSearch';
import { deleteHistory, readHistory, saveHistory } from './historyCache';
import useImageInputs from './useImageInputs';
import type { ImageResource } from './imageResources';
import { touchSession } from './sessionActivity';

type Submission = {
  id: string;
  text: string;
  workspace: string;
  session: string;
  priority: ChatPriority;
  taskId?: string;
  cancelRequested?: boolean;
  requestOptions?: RequestOptions;
  resources?: ImageResource[];
};

export default function useChatSession(hash: string, requestEvent: EventRequest) {
  const [priority, setPriority] = useState<ChatPriority>('urgent');
  const [queued, setQueued] = useState(false);
  const delivery = useRef<ReturnType<typeof submitChatEvent> | undefined>(undefined);
  const workspaceKey = useRef('');
  const params = new URLSearchParams(hash.split('?')[1]);
  const workspace = params.get('workspace') ?? '';
  const sessionId = params.get('session') ?? '';
  const [path, setPath] = useState(workspace);
  const { history: workspaceHistory, remember: rememberWorkspace } = useWorkspaceHistory();
  const [sessions, setSessions] = useState<Session[]>([]);
  const [draftChannel, setDraftChannel] = useState<string | null>(null);
  const [currentStatus, setCurrentStatus] = useState<SessionStatus>();
  const [transcript, setTranscript] = useState(emptyTranscript);
  const transcriptRef = useRef(transcript);
  transcriptRef.current = transcript;
  const historyCache = useRef(new Map<string, ReturnType<typeof emptyTranscript>>());
  const deletedHistory = useRef(new Set<string>());
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const [connected, setConnected] = useState(false);
  const [loading, setLoading] = useState(false);
  const [gateway, setGateway] = useState<Gateway>();
  const receive = useRef<((update: RuntimeUpdate) => void) | undefined>(undefined);
  const selection = useRef({ workspace, sessionId });
  selection.current = { workspace, sessionId };
  const createdStatus = useRef<SessionStatus | undefined>(undefined);
  const [error, setError] = useState('');
  const [deleteError, setDeleteError] = useState('');
  const [draft, setDraft] = useState('');
  const attachments = useImageInputs();
  const { clear: clearImages, restore: restoreImages, consume: consumeImages } = attachments;
  const imagesReady = attachments.images.every((image) => image.resource && !image.error);
  const [busy, setBusy] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [version, setVersion] = useState(0);
  const [unknown, setUnknown] = useState(false);
  const [queue, setQueue] = useState<Submission[]>([]);
  const [queuePaused, setQueuePaused] = useState(false);
  const [webSearch, setWebSearch] = useChatPreference('icarus.chat.autoWebSearch', true);
  const [deepSearch, setDeepSearch] = useChatPreference('icarus.chat.deepSearch', false);
  const client = useRef<Gateway | undefined>(undefined);
  const pending = useRef<Submission | undefined>(undefined);
  const working = useRef(false);
  const listedWorkspace = useRef('');
  const createdSession = useRef<Session | undefined>(undefined);
  const firstCreate = useRef<{ workspace: string; id: string; verify: boolean } | undefined>(
    undefined,
  );
  const transfer = useRef<
    { workspace: string; sessionId: string; submission?: Submission } | undefined
  >(undefined);
  const autoFirst = useRef<Submission | undefined>(undefined);
  const readySelection = useRef('');
  const titleRequests = useRef(new Set<string>());
  const guard = useUnsavedChanges(
    Boolean(draft) || attachments.images.length > 0 || queue.length > 0,
  );
  const requestTitle = useCallback(
    (connection: Gateway, session: string, targetWorkspace: string) => {
      const key = targetWorkspace + '\u0000' + session;
      if (titleRequests.current.has(key)) return;
      titleRequests.current.add(key);
      void connection
        .request<{ title: string | null }>('session.generate_title', {
          workspace_path: targetWorkspace,
          session_id: session,
        })
        .then(({ title }) => {
          if (
            title &&
            client.current === connection &&
            selection.current.workspace === targetWorkspace
          )
            setSessions((items) =>
              items.map((item) => (item.session_id === session ? { ...item, title } : item)),
            );
        })
        .catch(() => {
          // The original message remains a usable title when generation is unavailable.
        })
        .finally(() => titleRequests.current.delete(key));
    },
    [],
  );
  function go(fields: { workspace: string; session?: string }) {
    navigate('#/chat?' + new URLSearchParams(fields));
  }
  useEffect(() => {
    const refresh = () => setVersion((value) => value + 1);
    window.addEventListener(accountChanged, refresh);
    return () => window.removeEventListener(accountChanged, refresh);
  }, []);
  useEffect(() => {
    setPath(workspace);
    setCurrentStatus(undefined);
    if (sessionId || listedWorkspace.current !== workspace) setDraftChannel(null);
    setPriority('urgent');
    const moving = transfer.current;
    transfer.current = undefined;
    if (moving?.workspace === workspace && moving.sessionId === sessionId) {
      if (moving.submission) clearImages();
      autoFirst.current = moving.submission;
      return;
    }
    firstCreate.current = undefined;
    autoFirst.current = undefined;
    setDraft('');
    clearImages();
    setUnknown(false);
    setQueue([]);
    setQueuePaused(false);
    pending.current = undefined;
  }, [workspace, sessionId, clearImages]);
  useEffect(() => {
    readySelection.current = '';
    setConnected(false);
    setError('');
    setGateway(undefined);
    if (listedWorkspace.current !== workspace) {
      historyCache.current.clear();
      setSessions([]);
      listedWorkspace.current = workspace;
      createdSession.current = undefined;
      createdStatus.current = undefined;
    }
    if (!workspace) return;
    let stale = false;
    let opened = false;
    let reconnect: ReturnType<typeof setTimeout>;
    const retry = () => {
      reconnect = setTimeout(() => setVersion((value) => value + 1), 2000);
    };
    const connection = new Gateway(
      (update) => {
        if (!stale) receive.current?.(update);
      },
      () => {
        if (stale || !opened) return;
        delivery.current?.abort();
        setConnected(false);
        setError('对话连接已断开，正在重新连接 Agent。');
        retry();
      },
    );
    client.current = connection;
    async function connect() {
      await connection.ready;
      if (stale) return;
      opened = true;
      setGateway(connection);
      setConnected(true);
      const list = await connection.request<{ sessions: Session[] }>('session.list', {
        workspace_path: workspace,
      });
      if (stale) return;
      rememberWorkspace(workspace);
      const created = createdSession.current;
      if (created && !list.sessions.some((row) => row.session_id === created.session_id))
        setSessions([created, ...list.sessions]);
      else {
        createdSession.current = undefined;
        setSessions(list.sessions);
      }
    }
    connect().catch((error) => {
      if (stale) return;
      setError(error instanceof Error ? error.message : '连接失败');
      if (error instanceof AgentAccessError) {
        historyCache.current.clear();
        setSessions([]);
        setTranscript(emptyTranscript());
        setLoading(false);
      } else if (!opened) retry();
    });
    return () => {
      stale = true;
      clearTimeout(reconnect);
      connection.close();
      if (client.current === connection) client.current = undefined;
    };
  }, [workspace, version, rememberWorkspace]);

  useLayoutEffect(() => {
    const cacheKey = workspace + '\u0000' + sessionId;
    const cached = historyCache.current.get(cacheKey);
    workspaceKey.current = '';
    readySelection.current = '';
    setTranscript(cached ?? emptyTranscript());
    receive.current = undefined;
    setLoading(Boolean(workspace && sessionId));
    if (!gateway || client.current !== gateway || !sessionId) return;
    let stale = false;
    let ready = false;
    let key = '';
    const buffered: RuntimeUpdate[] = [];
    if (!cached)
      void readHistory(cacheKey).then((persisted) => {
        if (!stale && !ready && persisted) setTranscript(persisted);
      });
    receive.current = (update) => {
      if (
        stale ||
        selection.current.sessionId !== sessionId ||
        update.session_id !== sessionId ||
        (key && update.workspace_key !== key)
      )
        return;
      delivery.current?.receive(update);
      if (!ready) buffered.push(update);
      else {
        setTranscript((previous) => applyUpdate(previous, update, true));
        if (update.occurred_at)
          setSessions((items) => touchSession(items, sessionId, update.occurred_at!));
      }
    };
    async function load() {
      const started = performance.now();
      const fresh =
        createdStatus.current?.session_id === sessionId ? createdStatus.current : undefined;
      const status =
        fresh ??
        (await gateway!.request<SessionStatus>('session.get', {
          workspace_path: workspace,
          session_id: sessionId,
        }));
      if (stale) return;
      key = status.workspace_key;
      setCurrentStatus(status);
      if ('channel_id' in status) {
        setSessions((items) =>
          items.map((row) =>
            row.session_id === sessionId
              ? {
                  ...row,
                  channel_id: status.channel_id,
                  channel_locked: status.channel_locked,
                }
              : row,
          ),
        );
      }
      await gateway!.request('session.subscribe', { workspace_key: key, session_id: sessionId });
      if (stale) return;
      let state = cached ?? emptyTranscript();
      let cursor = [...state.seen].reduce((max, value) => Math.max(max, value), 0);
      if (!fresh)
        while (!stale) {
          const history = await gateway!.request<History>('session.get_history', {
            workspace_path: workspace,
            session_id: sessionId,
            after_sequence: cursor,
            limit: 500,
          });
          for (const update of history.records) state = applyUpdate(state, update);
          if (!history.has_more) break;
          if (history.next_after_sequence <= cursor)
            throw new Error('会话历史游标未推进，请检查 Gateway。');
          cursor = history.next_after_sequence;
        }
      if (stale) return;
      createdStatus.current = undefined;
      state = { ...state, tasks: status.active_task_ids.filter((id) => !state.finished.has(id)) };
      for (const update of buffered)
        if (update.workspace_key === key) {
          state = applyUpdate(state, update);
          if (update.occurred_at)
            setSessions((items) => touchSession(items, sessionId, update.occurred_at!));
        }
      ready = true;
      workspaceKey.current = key;
      readySelection.current = workspace + '\u0000' + sessionId;
      setTranscript(state);
      void saveHistory(cacheKey, state);
      setLoading(false);
      setError('');
      performance.clearMeasures('icarus.chat.history');
      performance.measure('icarus.chat.history', {
        start: started,
        detail: { records: state.seen.size, memoryCache: Boolean(cached) },
      });
      if (
        !sessionsRef.current.find((item) => item.session_id === sessionId)?.title &&
        state.items.some((item) => item.kind === 'user')
      )
        requestTitle(gateway!, sessionId, workspace);
    }
    load().catch((error) => {
      if (!stale) {
        if (!cached) setTranscript(emptyTranscript());
        setLoading(false);
        setError(error instanceof Error ? error.message : '加载失败');
      }
    });
    return () => {
      if (ready && !deletedHistory.current.has(cacheKey)) {
        void saveHistory(cacheKey, transcriptRef.current);
        historyCache.current.delete(cacheKey);
        historyCache.current.set(cacheKey, {
          ...transcriptRef.current,
          items: transcriptRef.current.items.map((item) => ({ ...item, live: false })),
        });
        if (historyCache.current.size > 12)
          historyCache.current.delete(historyCache.current.keys().next().value!);
      }
      stale = true;
      delivery.current?.abort();
      receive.current = undefined;
      if (key)
        void gateway
          .request('session.unsubscribe', { workspace_key: key, session_id: sessionId })
          .catch(() => {});
    };
  }, [gateway, workspace, sessionId, version, requestTitle]);

  useEffect(() => {
    if (
      loading ||
      !sessionId ||
      !workspace ||
      transcript.tasks.length ||
      deletedHistory.current.has(workspace + '\u0000' + sessionId)
    )
      return;
    const timer = setTimeout(() => {
      void saveHistory(workspace + '\u0000' + sessionId, transcript);
    }, 500);
    return () => clearTimeout(timer);
  }, [transcript, loading, workspace, sessionId]);

  async function createSession(firstText?: string, resources: ImageResource[] = []) {
    if (!client.current || working.current) return;
    working.current = true;
    setBusy(true);
    setError('');
    const gateway = client.current;
    const attempt =
      firstCreate.current?.workspace === workspace
        ? firstCreate.current
        : { workspace, id: crypto.randomUUID(), verify: false };
    firstCreate.current = attempt;
    try {
      let session: SessionStatus | undefined;
      if (attempt.verify) {
        const list = await gateway.request<{ sessions: Session[] }>('session.list', {
          workspace_path: workspace,
        });
        if (list.sessions.some((item) => item.session_id === attempt.id))
          session = await gateway.request<SessionStatus>('session.get', {
            workspace_path: workspace,
            session_id: attempt.id,
          });
      }
      if (!session) {
        // A lost reply is reconciled against this ID on an explicit retry.
        attempt.verify = true;
        session = await gateway.request<SessionStatus>('session.create', {
          workspace_path: workspace,
          session_id: attempt.id,
          load_runtime: false,
          ...(draftChannel && { channel_id: draftChannel }),
        });
        createdStatus.current = session;
      }
      if (
        client.current !== gateway ||
        selection.current.workspace !== workspace ||
        selection.current.sessionId !== sessionId
      )
        return;
      const fresh = {
        session_id: session.session_id,
        channel_id: session.channel_id ?? draftChannel,
        channel_locked: session.channel_locked,
        first_user_input: '',
        created_at: new Date().toISOString(),
      };
      createdSession.current = fresh;
      setSessions((previous) => [
        fresh,
        ...previous.filter((item) => item.session_id !== session.session_id),
      ]);
      transfer.current = {
        workspace,
        sessionId: session.session_id,
        submission:
          firstText || resources.length
            ? {
                id: crypto.randomUUID(),
                text: firstText ?? '',
                priority,
                resources,
                workspace,
                session: session.session_id,
                requestOptions: searchPreference(webSearch, deepSearch),
              }
            : undefined,
      };
      firstCreate.current = undefined;
      guard.markSaved();
      go({ workspace, session: session.session_id });
    } catch (error) {
      if (selection.current.workspace === workspace && selection.current.sessionId === sessionId)
        setError(
          error instanceof RpcError
            ? error.message
            : '创建结果尚未确认。重连后点击发送，将核对同一会话，不会自动发送或另建会话。',
        );
    } finally {
      working.current = false;
      setBusy(false);
    }
  }
  async function deleteSessions(ids: string[]) {
    if (!client.current || working.current) return [];
    if (
      ids.includes(sessionId) &&
      (transcript.tasks.length > 0 || draft || attachments.images.length > 0 || queue.length > 0)
    ) {
      setDeleteError('当前会话正在执行或有未发送的内容，请处理后再删除。');
      return [];
    }
    working.current = true;
    setBusy(true);
    setError('');
    setDeleteError('');
    const connection = client.current;
    const deleted: string[] = [];
    try {
      for (const id of new Set(ids)) {
        const result = await connection.request<{ status: string }>('session.delete', {
          workspace_path: workspace,
          session_id: id,
        });
        if (client.current !== connection) break;
        if (result.status === 'busy') throw new Error('会话正在执行，请停止后再删除。');
        if (!['discarded', 'not_found'].includes(result.status))
          throw new Error('删除失败，请重试。');
        deleted.push(id);
        deletedHistory.current.add(workspace + '\u0000' + id);
        historyCache.current.delete(workspace + '\u0000' + id);
        void deleteHistory(workspace + '\u0000' + id);
        setSessions((items) => items.filter((item) => item.session_id !== id));
        if (createdSession.current?.session_id === id) createdSession.current = undefined;
        if (createdStatus.current?.session_id === id) createdStatus.current = undefined;
      }
    } catch (error) {
      const message = error instanceof Error ? error.message : '删除失败';
      setError(message);
      setDeleteError(message);
    } finally {
      if (client.current === connection && deleted.includes(sessionId)) {
        const remaining = sessions.filter((item) => !deleted.includes(item.session_id));
        go({ workspace, ...(remaining[0] ? { session: remaining[0].session_id } : {}) });
      }
      working.current = false;
      setBusy(false);
    }
    return deleted;
  }
  async function deleteSession(id: string) {
    return (await deleteSessions([id])).includes(id);
  }

  async function renameSession(id: string, title: string) {
    const connection = client.current;
    if (!connection || !title.trim()) return false;
    try {
      const result = await connection.request<{ title: string }>('session.rename', {
        workspace_path: workspace,
        session_id: id,
        title: title.trim(),
      });
      if (client.current !== connection) return false;
      setSessions((items) =>
        items.map((item) => (item.session_id === id ? { ...item, title: result.title } : item)),
      );
      setError('');
      return true;
    } catch (error) {
      setError(error instanceof Error ? error.message : '重命名失败');
      return false;
    }
  }

  const dispatch = useCallback(
    async (submission: Submission, fromQueue = false) => {
      if (
        !client.current ||
        !connected ||
        loading ||
        !sessionId ||
        working.current ||
        submission.workspace !== workspace ||
        submission.session !== sessionId
      )
        return;
      working.current = true;
      setSubmitting(true);
      if (!fromQueue && !submission.taskId) setPriority('urgent');
      setError('');
      pending.current = submission;
      const previousSession = sessions.find((item) => item.session_id === submission.session);
      const optimisticId = `pending:${submission.id}`;
      const nextDraft = fromQueue
        ? draft
        : unknown && draft.startsWith(submission.text + '\n')
          ? draft.slice(submission.text.length + 1)
          : '';
      const remainingImages = attachments.images.some(
        (image) =>
          fromQueue ||
          !submission.resources?.some(
            (resource) => resource.resource_id === image.resource?.resource_id,
          ),
      );
      if (!nextDraft && !remainingImages && queue.length <= (fromQueue ? 1 : 0)) guard.markSaved();
      if (fromQueue) setQueue((items) => items.filter((item) => item.id !== submission.id));
      else {
        setDraft(nextDraft);
        consumeImages(submission.resources ?? []);
      }
      setSessions((previous) =>
        previous.map((item) =>
          item.session_id === submission.session
            ? { ...item, first_user_input: item.first_user_input || submission.text || '[Image]' }
            : item,
        ),
      );
      setTranscript((previous) => ({
        ...previous,
        items: previous.items.some((item) => item.submissionId === submission.id)
          ? previous.items
          : [
              ...previous.items,
              {
                id: optimisticId,
                submissionId: submission.id,
                taskId: submission.taskId,
                kind: 'user',
                text: submission.text,
                resources: submission.resources,
                final: true,
                pending: true,
                label: submission.taskId ? '引导待应用' : undefined,
              },
            ],
      }));
      const gateway = client.current;
      try {
        let result: { task_id: string; status?: string; completed?: boolean };
        if (submission.taskId) {
          result = await gateway.request('session.steer', {
            workspace_path: submission.workspace,
            session_id: submission.session,
            prompt: submission.text,
            submission_id: submission.id,
            task_id: submission.taskId,
            ...(submission.resources?.length ? { resources: submission.resources } : {}),
          });
        } else {
          if (!workspaceKey.current) throw new RpcError('尚未订阅当前会话，请重新连接。');
          submission.requestOptions ??= { deep_search: false };
          if (!submission.requestOptions.local_time)
            Object.assign(submission.requestOptions, localClock());
          delivery.current = submitChatEvent(
            requestEvent,
            {
              priority: submission.priority,
              workspace_key: workspaceKey.current,
              session_id: submission.session,
              submission_id: submission.id,
              content: submission.text,
              ...(submission.resources?.length ? { resources: submission.resources } : {}),
              request_options: submission.requestOptions,
            },
            () => setQueued(true),
          );
          result = await delivery.current.receipt;
        }
        if (
          client.current !== gateway ||
          selection.current.workspace !== submission.workspace ||
          selection.current.sessionId !== submission.session
        )
          return;
        if (submission.taskId && result.status !== 'accepted')
          throw new RpcError(
            result.status === 'already_cancelling'
              ? '当前任务正在停止，消息已恢复，请排队发送。'
              : result.status === 'not_running'
                ? '当前任务已结束，消息已恢复，请重新发送。'
                : '引导未被接受，消息已恢复。',
          );
        pending.current = undefined;
        setUnknown(false);
        // A fast task may already have completed while the WebSocket was reconnecting.
        if (result.completed && !transcriptRef.current.finished.has(result.task_id)) {
          setVersion((value) => value + 1);
          return;
        }
        setTranscript((previous) => ({
          ...previous,
          items: previous.items.map((item) =>
            item.id === optimisticId
              ? {
                  ...item,
                  taskId: result.task_id,
                  ...(submission.taskId && previous.finished.has(result.task_id)
                    ? { pending: false, label: '引导未应用' }
                    : {}),
                }
              : item,
          ),
          tasks: previous.finished.has(result.task_id)
            ? previous.tasks
            : [...new Set([...previous.tasks, result.task_id])],
        }));
        setSessions((previous) =>
          touchSession(
            previous.map((item) =>
              item.session_id === submission.session
                ? {
                    ...item,
                    first_user_input: item.first_user_input || submission.text || '[Image]',
                  }
                : item,
            ),
            submission.session,
            new Date().toISOString(),
          ),
        );
        if (!sessions.find((item) => item.session_id === submission.session)?.title)
          requestTitle(gateway, submission.session, submission.workspace);
        if (
          submission.cancelRequested &&
          !submission.taskId &&
          !transcriptRef.current.finished.has(result.task_id)
        ) {
          try {
            await gateway.request('session.cancel', {
              workspace_path: submission.workspace,
              session_id: submission.session,
              task_id: result.task_id,
            });
          } catch (error) {
            if (
              client.current === gateway &&
              selection.current.sessionId === submission.session &&
              selection.current.workspace === submission.workspace
            )
              setError(error instanceof Error ? error.message : '停止失败');
          }
        }
      } catch (error) {
        if (
          client.current !== gateway ||
          selection.current.workspace !== submission.workspace ||
          selection.current.sessionId !== submission.session
        )
          return;
        const uncertain = !(error instanceof RpcError);
        setUnknown(uncertain);
        if (!submission.taskId) setPriority(submission.priority);
        setQueuePaused(true);
        if (!uncertain && previousSession && !previousSession.first_user_input)
          setSessions((items) =>
            items.map((item) =>
              item.session_id === submission.session
                ? { ...item, first_user_input: previousSession.first_user_input }
                : item,
            ),
          );
        setDraft((current) => (current ? submission.text + '\n' + current : submission.text));
        restoreImages(submission.resources ?? [], submission.workspace, submission.session);
        setTranscript((previous) => ({
          ...previous,
          items: previous.items.filter((item) => item.id !== optimisticId),
        }));
        setError(
          uncertain ? '发送结果尚未确认。请先核对会话历史，重试将复用原提交标识。' : error.message,
        );
        if (!uncertain) pending.current = undefined;
      } finally {
        delivery.current = undefined;
        working.current = false;
        setQueued(false);
        setSubmitting(false);
      }
    },
    [
      requestEvent,
      connected,
      loading,
      sessionId,
      workspace,
      sessions,
      draft,
      unknown,
      guard,
      queue.length,
      requestTitle,
      attachments.images,
      consumeImages,
      restoreImages,
    ],
  );

  useEffect(() => {
    const first = autoFirst.current;
    if (
      !first ||
      !connected ||
      loading ||
      busy ||
      submitting ||
      error ||
      working.current ||
      readySelection.current !== workspace + '\u0000' + sessionId ||
      first.workspace !== workspace ||
      first.session !== sessionId
    )
      return;
    autoFirst.current = undefined;
    void dispatch(first);
  }, [connected, loading, busy, submitting, error, workspace, sessionId, dispatch]);

  // A disconnect or lost event receipt may precede the matching message in live or replayed history.
  useEffect(() => {
    const submission = pending.current;
    if (
      !unknown ||
      !connected ||
      loading ||
      !gateway ||
      client.current !== gateway ||
      !submission ||
      submission.taskId ||
      submission.session !== sessionId ||
      submission.workspace !== workspace ||
      readySelection.current !== workspace + '\u0000' + sessionId
    )
      return;
    const message = transcript.items.find(
      (item) => item.kind === 'user' && !item.pending && item.submissionId === submission.id,
    );
    if (!message?.taskId) return;
    pending.current = undefined;
    setUnknown(false);
    setError('');
    setPriority('urgent');
    setDraft((current) =>
      current === submission.text
        ? ''
        : current.startsWith(submission.text + '\n')
          ? current.slice(submission.text.length + 1)
          : current,
    );
    consumeImages(submission.resources ?? []);
    if (submission.cancelRequested && !transcript.finished.has(message.taskId)) {
      void gateway
        .request('session.cancel', {
          workspace_path: workspace,
          session_id: sessionId,
          task_id: message.taskId,
        })
        .catch((error) => {
          if (client.current === gateway && selection.current.sessionId === sessionId)
            setError(error instanceof Error ? error.message : '停止失败');
        });
    }
  }, [unknown, connected, loading, gateway, sessionId, workspace, transcript, consumeImages]);

  useEffect(() => {
    if (
      queue.length &&
      readySelection.current === workspace + '\u0000' + sessionId &&
      !queuePaused &&
      !unknown &&
      !error &&
      !guard.confirming &&
      connected &&
      !loading &&
      !busy &&
      !submitting &&
      transcript.tasks.length === 0 &&
      !working.current
    )
      void dispatch(queue[0], true);
  }, [
    queue,
    workspace,
    sessionId,
    queuePaused,
    unknown,
    error,
    guard.confirming,
    connected,
    loading,
    busy,
    submitting,
    transcript.tasks.length,
    dispatch,
  ]);

  async function send(steer = false) {
    if (
      channelLocked ||
      !client.current ||
      !connected ||
      loading ||
      busy ||
      !imagesReady ||
      (!draft.trim() && !attachments.images.length)
    )
      return;
    const resources = attachments.images.flatMap((image) =>
      image.resource ? [image.resource] : [],
    );
    if (!sessionId) {
      if (!working.current && !steer) await createSession(draft.trim(), resources);
      return;
    }
    if (unknown) {
      if (pending.current && !working.current) await dispatch(pending.current);
      return;
    }
    if (steer && (working.current || !transcript.tasks.length)) return;
    const submission: Submission = {
      id: crypto.randomUUID(),
      text: draft.trim(),
      priority,
      resources,
      workspace,
      session: sessionId,
      requestOptions: searchPreference(webSearch, deepSearch),
      ...(steer ? { taskId: transcript.tasks[0] } : {}),
    };
    if (!steer && (submitting || transcript.tasks.length || queue.length)) {
      setQueue((items) => [...items, submission]);
      setPriority('urgent');
      setDraft('');
      clearImages();
    } else await dispatch(submission);
  }

  async function cancel() {
    setQueuePaused(true);
    if (submitting && pending.current) {
      if (!pending.current.taskId) {
        pending.current.cancelRequested = true;
        return;
      }
      // Steering already has a task ID; stopping need not wait for its reply.
      if (!client.current) return;
      setBusy(true);
      try {
        await client.current.request('session.cancel', {
          workspace_path: workspace,
          session_id: sessionId,
          task_id: pending.current.taskId,
        });
      } catch (error) {
        setError(error instanceof Error ? error.message : '取消失败');
      } finally {
        setBusy(false);
      }
      return;
    }
    if (!client.current || working.current) return;
    working.current = true;
    setBusy(true);
    try {
      for (const task of transcript.tasks)
        await client.current.request('session.cancel', {
          workspace_path: workspace,
          session_id: sessionId,
          task_id: task,
        });
    } catch (error) {
      setError(error instanceof Error ? error.message : '取消失败');
    } finally {
      working.current = false;
      setBusy(false);
    }
  }

  const current =
    currentStatus?.session_id === sessionId
      ? currentStatus
      : sessions.find((s) => s.session_id === sessionId);
  const channelId = sessionId ? (current?.channel_id ?? null) : draftChannel;
  const channelLocked = Boolean(sessionId && current?.channel_locked);
  const canSetChannel =
    connected &&
    !channelLocked &&
    !busy &&
    !loading &&
    !submitting &&
    !unknown &&
    !queue.length &&
    !transcript.tasks.length;

  async function setChannel(id: string | null) {
    if (!client.current || working.current || !canSetChannel)
      throw new Error('当前会话暂时无法更换主题。');
    if (id === channelId) return;
    if (!sessionId) {
      firstCreate.current = undefined;
      setDraftChannel(id);
      return;
    }
    const connection = client.current;
    working.current = true;
    setBusy(true);
    try {
      const result = await connection.request<{ channel_id: string | null }>(
        'session.set_channel',
        {
          workspace_path: workspace,
          session_id: sessionId,
          channel_id: id,
        },
      );
      if (client.current !== connection || selection.current.workspace !== workspace) return;
      if (result.channel_id !== id) throw new Error('主题保存结果未确认，请重新连接。');
      setSessions((items) =>
        items.map((row) => (row.session_id === sessionId ? { ...row, channel_id: id } : row)),
      );
      setCurrentStatus((status) =>
        status?.session_id === sessionId ? { ...status, channel_id: id } : status,
      );
      if (createdSession.current?.session_id === sessionId) createdSession.current.channel_id = id;
    } finally {
      working.current = false;
      setBusy(false);
    }
  }

  return {
    channelId,
    channelLocked,
    canSetChannel,
    setChannel,
    setDraftChannel,
    workspace,
    sessionId,
    path,
    setPath,
    workspaceHistory,
    sessions,
    transcript,
    connected,
    loading,
    error,
    draft,
    setDraft,
    attachments,
    imagesReady,
    busy,
    submitting,
    queued,
    priority,
    setPriority,
    unknown,
    queue,
    queuePaused,
    webSearch,
    setWebSearch,
    deepSearch,
    setDeepSearch,
    resumeQueue: () => setQueuePaused(false),
    removeQueued: (id: string) => setQueue((items) => items.filter((item) => item.id !== id)),
    editQueued: (id: string) => {
      const item = queue.find((item) => item.id === id);
      if (!item) return;
      setQueuePaused(true);
      setPriority(item.priority);
      setQueue((items) => items.filter((item) => item.id !== id));
      setDraft((current) => (current ? current + '\n' + item.text : item.text));
      restoreImages(item.resources ?? [], item.workspace, item.session);
    },
    guard,
    go,
    connectWorkspace: () => {
      const destination = path.trim();
      if (!destination || busy || submitting) return;
      if (!workspace && !sessionId) {
        transfer.current = { workspace: destination, sessionId: '' };
        guard.markSaved();
      }
      go({ workspace: destination });
    },
    createSession,
    requestPersonaConsolidation: (sourceWorkspace: string, sourceSessionId: string) => {
      const connection = client.current;
      if (!connection || !connected || !sourceWorkspace || !sourceSessionId) return;
      void connection
        .request('session.consolidate_persona', {
          workspace_path: sourceWorkspace,
          session_id: sourceSessionId,
        })
        .catch(() => {});
    },
    deleteSession,
    deleteSessions,
    deleteError,
    renameSession,
    gateway,
    send,
    cancel,
    reconnect: () => setVersion((value) => value + 1),
    clearDraft: () => {
      firstCreate.current = undefined;
      autoFirst.current = undefined;
      pending.current = undefined;
      setUnknown(false);
      guard.markSaved();
      setDraft('');
      clearImages();
    },
    discardDraft: () => {
      firstCreate.current = undefined;
      autoFirst.current = undefined;
      pending.current = undefined;
      setUnknown(false);
      setDraft('');
      clearImages();
      setQueue([]);
      setQueuePaused(false);
      guard.discardChanges();
    },
  };
}
