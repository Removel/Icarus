type RequestAction =
  | UnifiedAction
  | 'memories'
  | 'memories/search'
  | 'memories/write'
  | 'memories/detail'
  | 'memories/knowledge'
  | 'services'
  | `services/${string}`
  | 'events'
  | `events/${string}`;
export type UnifiedAction = 'session' | 'login' | 'logout' | 'memory-check';

const loginReasons: Record<number, string> = {
  100006: '用户名或密码不正确。',
};

const proxyReasons: Record<number, string> = {
  401: 'WebUI 的服务凭据无效，请检查新版后端配置。',
  403: '记忆服务未开放用户调用，请检查服务登记与权限。',
  404: '新版后端未找到记忆服务，请检查服务登记。',
  502: '代理无法连接记忆服务。',
  503: '记忆服务未在线，请检查服务心跳。',
};

export class UnifiedError extends Error {
  readonly expired: boolean;
  readonly code: number;

  constructor(action: RequestAction, status: number, code: number, reasonCode?: unknown) {
    const memory = action.startsWith('memor');
    let reason = memory && status >= 400 ? proxyReasons[code] : undefined;
    if (action === 'login')
      reason = status === 429 ? '尝试次数过多，请稍后再试。' : loginReasons[code];
    if (action === 'memories' || action === 'memories/search' || action === 'memories/detail') {
      if (code === -2) reason = '记忆服务尚未配置。';
      if (code === 100004) reason = '该主题不存在或已删除，请重新选择主题。';
      if (status === 200 && code === 200001) reason = '记忆不存在或不可见，请刷新后重试。';
      if (status === 400 && code === 100001) reason = '记忆链接或筛选参数无效。';
    }
    if (action === 'memories/search') {
      if (reasonCode === 'embedding') reason = '语义检索所需的模型暂不可用，请稍后重试。';
      if (status === 504 || code === 900003) reason = '搜索超时，请重试。';
    }
    if (action === 'memories/detail') {
      if (reasonCode === 'graph-scope')
        reason = '关系图谱暂不可用、缺少图投影或查询范围过大。可缩小深度后重试。';
      if (reasonCode === 'graph-timeout') reason = '关系图谱查询超时，请重试。';
      if (reasonCode === 'graph-error') reason = '关系图谱服务暂不可用，请重试。';
      if (!reason && status === 200 && code === 900002) reason = '正文或关系读取服务尚未配置。';
      if (status === 200 && code === 900006) reason = '文档存储异常，暂时无法读取正文。';
    }
    if (!memory && action !== 'login' && action !== 'logout') {
      if (code === -2)
        reason = action.startsWith('events')
          ? 'Event 服务或审批代理尚未配置。'
          : 'Service Manage 尚未配置。';
      if (status === 404 && code === 300001) reason = '记录尚未可见或已不存在。';
      if (status === 409 && code === 300002)
        reason =
          action === 'events' ? '提交标识已用于其他消息，请核对会话记录。' : '该服务名称已被使用。';
      if (action.startsWith('services') && code === 100007)
        reason = '当前 WebUI 凭据没有服务管理权限。';
      if (action.startsWith('services') && code === 100006 && status === 502)
        reason = 'Service Manage 拒绝了 WebUI 的服务凭据。';
      if (status === 409 && code === 300003)
        reason = action.startsWith('events')
          ? '审批状态已变化，请重新读取。'
          : '服务当前不满足操作条件。';
      if (status === 400 && code === 100001) reason = '请检查请求中的内容或筛选条件。';
    }
    const expired = status === 401 && code === 100006;
    const detail = code > 0 ? `业务码 ${code}` : `HTTP ${status}`;
    super(
      reason ?? (expired ? '请先在「账户 → 登录」中登录。' : `统一服务请求失败（${detail}）。`),
    );
    this.code = code;
    this.expired = expired;
  }
}

export async function request(
  action: RequestAction,
  signal: AbortSignal,
  body?: object,
  query = '',
  serviceMethod?: 'PATCH' | 'DELETE',
): Promise<unknown> {
  const response = await fetch(`/api/unified/${action}${query}`, {
    method:
      serviceMethod ??
      (action === 'memories/write' ||
      action === 'memories/knowledge' ||
      action === 'memories/search' ||
      action === 'login' ||
      action === 'logout' ||
      (['events', 'services'].includes(action) && body !== undefined) ||
      (action.startsWith('services/') && action.endsWith('/keys/reset')) ||
      action.endsWith('/approval')
        ? 'POST'
        : 'GET'),
    headers: { 'X-Icarus-WebUI': '1', ...(body && { 'Content-Type': 'application/json' }) },
    body: JSON.stringify(body),
    cache: 'no-store',
    redirect: 'error',
    signal,
  });
  const result = await response.json().catch(() => null);
  if (action === 'memories/write' || action === 'memories/knowledge') {
    const data = result?.data;
    if (response.ok && result?.code === 0 && data?.outcome === 'saved') return data;
    const outcome = ['graph', 'unverified', 'rejected', 'unknown'].includes(data?.outcome)
      ? data.outcome
      : [401, 403, 404].includes(response.status)
        ? 'rejected'
        : 'unknown';
    return { outcome, id: data?.id, code: result?.code, reason: data?.reason };
  }
  if (!response.ok || result?.code !== 0 || !('data' in result))
    throw new UnifiedError(
      action,
      response.status,
      Number.isInteger(result?.code) ? result.code : -1,
      result?.data?.reason,
    );
  return result.data;
}

export function writeMemory(body: object & { kind?: unknown }) {
  if (body.kind === 'knowledge-file') {
    const fields = { ...body };
    delete fields.kind;
    return request('memories/knowledge', AbortSignal.timeout(45000), fields);
  }
  return request('memories/write', AbortSignal.timeout(45000), body);
}

export function readMemoryDetail(params: URLSearchParams, signal: AbortSignal) {
  return request('memories/detail', signal, undefined, `?${params}`);
}

export function readMemories(params: URLSearchParams, signal: AbortSignal) {
  const filters = new URLSearchParams(params);
  const query = filters.get('q');
  const mode = filters.get('mode') ?? undefined;
  filters.delete('q');
  filters.delete('mode');
  const suffix = filters.size ? `?${filters}` : '';
  return query === null
    ? request('memories', signal, undefined, suffix)
    : request('memories/search', signal, { query, mode }, suffix);
}

export async function unifiedRequest(action: UnifiedAction, signal: AbortSignal, body?: object) {
  const data = await request(action, signal, body);
  if (action === 'login' || action === 'logout') return null;
  if (!data || typeof data !== 'object') throw new Error('Missing response data');
  if (
    action === 'session' &&
    'enabled' in data &&
    typeof data.enabled === 'boolean' &&
    'signedIn' in data &&
    typeof data.signedIn === 'boolean'
  ) {
    return {
      enabled: data.enabled,
      signedIn: data.signedIn,
      username:
        data.signedIn && 'username' in data && typeof data.username === 'string'
          ? data.username
          : undefined,
      workspace:
        'workspace' in data && typeof data.workspace === 'string' ? data.workspace : undefined,
    };
  }
  if (
    action === 'memory-check' &&
    'total' in data &&
    typeof data.total === 'number' &&
    Number.isSafeInteger(data.total) &&
    data.total >= 0
  )
    return { total: data.total };
  throw new Error('Unexpected response data');
}
