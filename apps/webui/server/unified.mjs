import { readMemories, searchMemories, writeMemory } from './memories.mjs';
import { readMemoryDetail, writeAttributeLink, writeTopic } from './memory-details.mjs';
import { writeKnowledge } from './memory-knowledge.mjs';
import { changeMemoryLifecycle, readTrash } from './memory-trash.mjs';
import { isEventRoute, handleEventRequest } from './events.mjs';
import { forwardHttp, forwardWebSocket, rejectUpgrade } from './proxy.mjs';
import { createHash, randomBytes, timingSafeEqual } from 'node:crypto';

const prefix = '/api/unified';
const local = ['localhost', '127.0.0.1', '[::1]'];
const localSocket = ['127.0.0.1', '::1', '::ffff:127.0.0.1'];
const lifetime = 12 * 60 * 60 * 1000;

function endpoint(value) {
  if (!value) return;
  const url = new URL(value);
  if (
    (url.protocol !== 'https:' && !(url.protocol === 'http:' && local.includes(url.hostname))) ||
    url.username ||
    url.password ||
    url.pathname !== '/' ||
    url.search ||
    url.hash
  )
    throw new Error('Unified services require HTTPS origins (HTTP only on loopback).');
  return url.origin;
}

function send(res, status, code, data = null) {
  res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
  res.end(JSON.stringify({ code, data }));
}

async function jsonBody(req, limit = 4096) {
  if (req.headers['content-type']?.split(';')[0] !== 'application/json') return;
  let body = '';
  req.setEncoding('utf8');
  for await (const chunk of req) {
    if (body.length + chunk.length > limit) return;
    body += chunk;
  }
  try {
    return JSON.parse(body);
  } catch {
    return;
  }
}

// No caller-supplied URLs or forwarded headers. Backend credentials stay in this process.
async function call(url, method, key, signal, body) {
  const headers = { Accept: 'application/json' };
  const multipart = body instanceof globalThis.FormData;
  if (body && !multipart) headers['Content-Type'] = 'application/json';
  headers.Authorization = `Bearer ${key}`;
  const result = await fetch(url, {
    method,
    headers,
    signal,
    redirect: 'error',
    body: multipart ? body : JSON.stringify(body),
  });
  const json = await result.json();
  if (
    !Number.isInteger(json?.code) ||
    (!result.ok && json.code === 0) ||
    (!('data' in json) && result.ok)
  )
    throw new Error('Invalid backend response');
  return { status: result.status, code: json.code, data: json.data, error: json.error };
}

const digest = (value) => createHash('sha256').update(value).digest();

export function createUnifiedApi(env, origin) {
  const manager = endpoint(env.ICARUS_SERVICE_MANAGER_ENDPOINT);
  const eventEndpoint = endpoint(env.ICARUS_EVENT_ENDPOINT);
  const userKey = env.ICARUS_SERVICE_USER_KEY;
  const account = env.ICARUS_LOCAL_LOGIN_USERNAME;
  const password = env.ICARUS_LOCAL_LOGIN_PASSWORD;
  const target = env.ICARUS_MEMORY_TARGET;
  const agent = env.ICARUS_AGENT_TARGET;
  const workspace = env.ICARUS_AGENT_WORKSPACE?.trim();
  for (const name of [target, agent]) {
    if (name && (!/^[a-z0-9_-]{1,128}$/.test(name) || ['services', 'healthz'].includes(name)))
      throw new Error('Invalid Service Manage target name.');
  }
  const enabled = Boolean(manager || userKey || account || password);
  if (
    enabled &&
    (!manager ||
      !/^uk_[\w-]+$/.test(userKey ?? '') ||
      !account?.trim() ||
      account.length > 64 ||
      !password ||
      password.length < 16 ||
      password === userKey ||
      (origin &&
        new URL(origin).protocol !== 'https:' &&
        !local.includes(new URL(origin).hostname)))
  )
    throw new Error('Unified services require a loopback WebUI, Service Manage and a local login.');
  const accountDigest = enabled ? digest(account) : null;
  const passwordDigest = enabled ? digest(password) : null;
  const agentBase = enabled && agent ? `/proxy/${agent}` : null;
  const agentHeaders = { Authorization: `Bearer ${userKey}` };
  const writable = env.ICARUS_MEMORY_WRITE === '1';
  const knowledgeWritable = writable && env.ICARUS_MEMORY_KNOWLEDGE_WRITE === '1';
  const sessions = new Map();
  let loginFailures = 0;
  let resetFailuresAt = 0;

  function requestOrigin(req) {
    const host = req.headers.host;
    if (!origin && !local.some((name) => host === `${name}:${req.socket.localPort}`)) return;
    if (
      !localSocket.includes(req.socket.localAddress) ||
      !localSocket.includes(req.socket.remoteAddress)
    )
      return;
    const expected = new URL(origin || `http://${host}`);
    if (
      expected.host !== host ||
      (expected.protocol !== 'https:' && !local.includes(expected.hostname)) ||
      (req.headers.origin && req.headers.origin !== expected.origin) ||
      (req.headers['sec-fetch-site'] && req.headers['sec-fetch-site'] !== 'same-origin')
    )
      return;
    return expected;
  }

  function sessionId(req, suffix) {
    const name = `icarus_session_${suffix}=`;
    return req.headers.cookie
      ?.split(';')
      .map((item) => item.trim())
      .find((item) => item.startsWith(name))
      ?.slice(name.length);
  }

  function endSession(id) {
    const session = sessions.get(id);
    sessions.delete(id);
    for (const socket of session?.sockets ?? []) socket.destroy();
  }

  function currentSession(id) {
    const session = sessions.get(id);
    if (session && session.expires > Date.now()) return session;
    endSession(id);
  }

  const handle = async (req, res, next) => {
    const path = req.url.split('?')[0];
    if (path !== prefix && !path.startsWith(prefix + '/')) return next();
    const relativePath = path.slice(prefix.length);
    const route = `${req.method} ${relativePath}`;
    const expected = requestOrigin(req);
    const resources = relativePath === '/agent/resources';
    if (
      !expected ||
      (!['GET', 'HEAD'].includes(req.method) && req.headers.origin !== expected.origin) ||
      (!(resources && req.method === 'GET') && req.headers['x-icarus-webui'] !== '1')
    )
      return send(res, 403, -1);
    const suffix = expected.port || expected.protocol.slice(0, -1);
    const id = sessionId(req, suffix);
    const session = currentSession(id);
    const setCookie = (value, seconds) => {
      res.appendHeader(
        'Set-Cookie',
        `icarus_session_${suffix}=${value}; Path=${prefix}; HttpOnly; SameSite=Strict; Max-Age=${seconds}${expected.protocol === 'https:' ? '; Secure' : ''}`,
      );
    };
    if (route === 'GET /session')
      return send(res, 200, 0, {
        enabled,
        signedIn: Boolean(session),
        ...(session && { username: account }),
        eventsEnabled: enabled && !!eventEndpoint,
        agentEnabled: !!agentBase,
        ...(session && agentBase && workspace && { workspace }),
      });
    if (!enabled) return send(res, 503, -2);
    if (resources) {
      if (!agentBase) return send(res, 503, -2);
      if (!session) return send(res, 401, 100006);
      if (!['GET', 'POST'].includes(req.method)) return send(res, 405, -1);
      const query = new URL(req.url, expected).search;
      return forwardHttp(
        req,
        res,
        new URL(manager),
        `${agentBase}/resources${query}`,
        agentHeaders,
      );
    }
    const knowledgeWriting = route === 'POST /memories/knowledge' && knowledgeWritable;
    const writing = knowledgeWriting || (route === 'POST /memories/write' && writable);
    const controller = new AbortController();
    const signal = AbortSignal.any([
      controller.signal,
      AbortSignal.timeout(writing ? 40000 : 15000),
    ]);
    res.once('close', () => controller.abort());
    try {
      if (route === 'POST /login') {
        const { username, password } = (await jsonBody(req)) ?? {};
        if (
          typeof username !== 'string' ||
          !username.trim() ||
          typeof password !== 'string' ||
          !password
        )
          return send(res, 400, -1);
        const now = Date.now();
        if (now >= resetFailuresAt) {
          loginFailures = 0;
          resetFailuresAt = now + 60_000;
        }
        if (loginFailures >= 10) return send(res, 429, -1);
        if (
          !timingSafeEqual(digest(username), accountDigest) ||
          !timingSafeEqual(digest(password), passwordDigest)
        ) {
          loginFailures++;
          return send(res, 401, 100006);
        }
        loginFailures = 0;
        endSession(id);
        for (const [key, value] of sessions) if (value.expires <= now) endSession(key);
        const newId = randomBytes(32).toString('hex');
        sessions.set(newId, { expires: now + lifetime, sockets: new Set() });
        setCookie(newId, lifetime / 1000);
        return send(res, 200, 0);
      }
      if (route === 'POST /logout') {
        endSession(id);
        setCookie('', 0);
        return send(res, 200, 0);
      }
      if (!session) return send(res, 401, 100006);
      if (isEventRoute(req.method, relativePath)) {
        const result = await handleEventRequest({
          method: req.method,
          path: relativePath,
          params: new URL(req.url, expected).searchParams,
          readBody: () => jsonBody(req, route === 'POST /events' ? 256 * 1024 : 16384),
          event:
            eventEndpoint &&
            ((path, method = 'GET', body) =>
              call(eventEndpoint + path, method, userKey, signal, body)),
          services: (path, method, body) => call(manager + path, method, userKey, signal, body),
          approve:
            agentBase &&
            (async (body) => {
              const result = await fetch(manager + agentBase + '/events/approval', {
                method: 'POST',
                headers: { ...agentHeaders, 'Content-Type': 'application/json' },
                body: JSON.stringify(body),
                redirect: 'error',
                signal,
              });
              if (!result.ok) return { status: result.status, code: result.status };
              const data = await result.json();
              if (!data?.event_id || typeof data.status !== 'string')
                throw new Error('Invalid approval response');
              return { status: 200, code: 0, data };
            }),
        });
        if (!currentSession(id)) return send(res, 401, 100006);
        return send(res, result.status, result.code, result.data);
      }
      if (
        !writing &&
        ![
          'GET /memory-check',
          'GET /memories',
          'GET /memories/detail',
          'POST /memories/search',
        ].includes(route)
      )
        return send(res, 404, -1);
      if (!target) return send(res, 503, -2);

      async function memoryRequest(path, body, method = body ? 'POST' : 'GET') {
        const result = await call(
          `${manager}/proxy/${target}${path}`,
          method,
          userKey,
          signal,
          body,
        );
        return currentSession(id) ? result : { status: 401, code: 100006 };
      }
      if (writing) {
        if (knowledgeWriting) {
          const result = await writeKnowledge(await jsonBody(req, 416 * 1024), memoryRequest);
          return send(res, result.status, result.code, result.data);
        }
        const input = await jsonBody(req, 65536);
        const result =
          input?.kind === 'attribute-link'
            ? await writeAttributeLink(input, memoryRequest)
            : ['memory-lifecycle', 'topic-trash'].includes(input?.kind)
              ? await changeMemoryLifecycle(input, memoryRequest)
              : input?.kind === 'topic'
                ? await writeTopic(input, memoryRequest)
                : await writeMemory(input, memoryRequest);
        return send(res, result.status, result.code, result.data);
      }
      if (route === 'GET /memories/detail') {
        const params = new URL(req.url, expected).searchParams;
        const { status, code, data } = await readMemoryDetail(params, memoryRequest);
        const isGraph = ['graph', 'evolution'].includes(params.get('section'));
        const reason =
          isGraph &&
          (code === 900002
            ? 'graph-scope'
            : code === 900003 || status === 504
              ? 'graph-timeout'
              : code === 900005
                ? 'graph-error'
                : null);
        return send(
          res,
          status,
          code,
          code === 0
            ? params.get('section') === 'topics'
              ? { ...data, writable }
              : data
            : reason
              ? { reason }
              : null,
        );
      }
      if (route === 'GET /memories' || route === 'POST /memories/search') {
        const params = new URL(req.url, expected).searchParams;
        const { status, code, data } =
          route === 'GET /memories'
            ? params.get('status') === 'deleted'
              ? await readTrash(params, memoryRequest)
              : await readMemories(params, memoryRequest)
            : await searchMemories(params, (await jsonBody(req)) ?? undefined, memoryRequest);
        if (code !== 0)
          return send(res, status, code, route === 'POST /memories/search' ? data : null);
        return send(res, status, code, {
          ...data,
          writable,
          ...(knowledgeWritable && { knowledgeWritable }),
        });
      }
      const { status, code, data } = await memoryRequest(
        '/api/domain/memories?status=active&page=1&limit=1',
      );
      if (code !== 0) return send(res, status, code);
      if (!Number.isSafeInteger(data?.total) || data.total < 0 || !Array.isArray(data.items))
        return send(res, 502, -1);
      return send(res, 200, 0, { total: data.total });
    } catch {
      if (!res.destroyed) send(res, signal.aborted ? 504 : 502, -1);
    }
  };
  handle.upgrade = (req, socket, head) => {
    if (req.url !== prefix + '/agent/rpc') return false;
    const expected = requestOrigin(req);
    if (
      !expected ||
      req.headers.origin !== expected.origin ||
      req.headers.upgrade?.toLowerCase() !== 'websocket'
    ) {
      rejectUpgrade(socket, '403 Forbidden');
    } else if (!agentBase) {
      rejectUpgrade(socket, '503 Service Unavailable');
    } else {
      const id = sessionId(req, expected.port || expected.protocol.slice(0, -1));
      const session = currentSession(id);
      if (!session) rejectUpgrade(socket, '401 Unauthorized');
      else {
        session.sockets.add(socket);
        const expiry = setTimeout(() => endSession(id), session.expires - Date.now());
        socket.on('close', () => {
          clearTimeout(expiry);
          session.sockets.delete(socket);
        });
        forwardWebSocket(req, socket, head, new URL(manager), agentBase + '/rpc', agentHeaders);
      }
    }
    return true;
  };
  return handle;
}
