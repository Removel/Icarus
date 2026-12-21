const uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}';
const eventPath = new RegExp(`^/events/(${uuid})(/approval)?$`, 'i');
const servicePath = new RegExp(`^/services/${uuid}$`, 'i');
const resetKeyPath = new RegExp(`^/services/${uuid}/keys/reset$`, 'i');
const keyPrefixes = { service: 'sk_', user: 'uk_', agent: 'ak_' };
const filterNames = new Set(['service_id', 'delivery_status', 'status', 'page', 'page_size']);
const badRequest = { status: 400, code: 100001 };

export function isEventRoute(method, path) {
  if (path === '/services') return method === 'GET' || method === 'POST';
  if (servicePath.test(path)) return ['GET', 'PATCH', 'DELETE'].includes(method);
  if (resetKeyPath.test(path)) return method === 'POST';
  if (path === '/events') return method === 'GET' || method === 'POST';
  const match = eventPath.exec(path);
  return !!match && method === (match[2] ? 'POST' : 'GET');
}

function eventResult(result) {
  if (result.code === 0) return result;
  const status =
    {
      100001: 400,
      100002: 400,
      100003: 400,
      100006: 502,
      100007: 403,
      300001: 404,
      300002: 409,
      300003: 409,
      900003: 504,
    }[result.code] ?? (result.status >= 400 ? result.status : 503);
  return { status, code: result.code };
}

function onlyFields(value, names) {
  return (
    value !== null &&
    typeof value === 'object' &&
    !Array.isArray(value) &&
    Object.keys(value).every((key) => names.includes(key))
  );
}

function safeSegment(value) {
  return typeof value === 'string' && value !== '.' && value !== '..' && /^[\w.-]+$/.test(value);
}

function validResource(resource) {
  return (
    onlyFields(resource, ['resource_id', 'media_type']) &&
    typeof resource.resource_id === 'string' &&
    resource.resource_id.split('/').every(safeSegment) &&
    (resource.media_type === undefined ||
      ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(resource.media_type))
  );
}

function validOptions(options) {
  return (
    onlyFields(options, ['web_search', 'deep_search', 'local_time', 'time_zone']) &&
    Object.entries(options).every(([key, value]) =>
      key === 'web_search' || key === 'deep_search'
        ? typeof value === 'boolean'
        : typeof value === 'string' && [...value].length <= 100,
    )
  );
}

function eventBody(body) {
  if (
    typeof body?.content !== 'string' ||
    body.content.includes('\0') ||
    !['normal', 'urgent'].includes(body.priority)
  )
    return;
  const content = body.content.trim();
  const fields = ['kind', 'content', 'priority'];
  if (body.kind === undefined || body.kind === 'observation') {
    if (!onlyFields(body, fields) || !content || content.length > 3000) return;
    return { ...body, content, sender: 'webui' };
  }
  const { workspace_key, session_id, submission_id, resources = [], request_options } = body;
  if (
    body.kind !== 'chat' ||
    !onlyFields(body, [
      ...fields,
      'workspace_key',
      'session_id',
      'submission_id',
      'resources',
      'request_options',
    ]) ||
    !safeSegment(workspace_key) ||
    workspace_key.length > 128 ||
    !safeSegment(session_id) ||
    session_id.length > 128 ||
    typeof submission_id !== 'string' ||
    !submission_id.trim() ||
    submission_id.includes('\0') ||
    [...submission_id].length > 128 ||
    !Array.isArray(resources) ||
    !resources.every(validResource) ||
    (!content && !resources.length) ||
    (request_options !== undefined && !validOptions(request_options))
  )
    return;
  // The backend fingerprints the original text and distinguishes false from omitted options.
  return { ...body, sender: 'webui' };
}

export async function handleEventRequest({
  method,
  path,
  params,
  readBody,
  event,
  services,
  approve,
}) {
  if (resetKeyPath.test(path)) {
    if (params.size) return badRequest;
    const body = await readBody();
    const type = body?.key_type;
    if (
      typeof type !== 'string' ||
      !Object.hasOwn(keyPrefixes, type) ||
      Object.keys(body).length !== 1
    )
      return badRequest;
    const result = eventResult(await services(path, method, { key_type: type }));
    if (result.code !== 0) return result;
    const key = result.data?.key;
    if (
      typeof key !== 'string' ||
      !key.startsWith(keyPrefixes[type]) ||
      !/^[\w-]+$/.test(key.slice(3))
    )
      return { status: 502, code: -1 };
    return { ...result, data: { key } };
  }
  if (path === '/services' || servicePath.test(path)) {
    if (params.size) return badRequest;
    if (method === 'GET' || method === 'DELETE') return eventResult(await services(path, method));
    const body = await readBody();
    if (!body || typeof body !== 'object' || Array.isArray(body)) return badRequest;
    const validators = {
      service_name: (value) => typeof value === 'string' && /^[a-z0-9_-]{1,128}$/.test(value),
      url: (value) => typeof value === 'string',
      allow_user_control: (value) => typeof value === 'boolean',
      allow_agent_control: (value) => typeof value === 'boolean',
    };
    if (method === 'PATCH') validators.enabled = (value) => typeof value === 'boolean';
    const fields = Object.keys(body);
    if (
      !fields.length ||
      (method === 'POST' && fields.length !== Object.keys(validators).length) ||
      fields.some((key) => !Object.hasOwn(validators, key) || !validators[key](body[key]))
    )
      return badRequest;
    return eventResult(await services(path, method, body));
  }
  if (!event) return { status: 503, code: -2 };

  if (path === '/events' && method === 'GET') {
    for (const key of params.keys()) {
      if (!filterNames.has(key) || params.getAll(key).length !== 1) return badRequest;
    }
    return eventResult(await event(`/events?${params}`));
  }
  if (path === '/events') {
    if (params.size) return badRequest;
    const body = eventBody(await readBody());
    if (!body) return badRequest;
    const result = eventResult(await event('/events', 'POST', body));
    if (result.code === 0 && !eventPath.test(`/events/${result.data?.event_id}`))
      return { status: 502, code: -1 };
    return result;
  }

  const [, id, approval] = eventPath.exec(path);
  if (!approval) return eventResult(await event(`/events/${id}`));
  const body = await readBody();
  if (
    !['allow', 'deny'].includes(body?.decision) ||
    typeof body.request_id !== 'string' ||
    (body.note !== undefined && (typeof body.note !== 'string' || body.note.length > 1000))
  )
    return badRequest;
  const current = eventResult(await event(`/events/${id}`));
  if (current.code !== 0) return current;
  const result = current.data?.result;
  if (
    result?.status !== 'waiting_approval' ||
    result.approval_request?.request_id !== body.request_id
  )
    return { status: 409, code: 300003 };
  if (!approve) return { status: 503, code: -2 };
  return approve({ request_id: body.request_id, decision: body.decision, note: body.note });
}
