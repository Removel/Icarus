import { URLSearchParams } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

export const uuid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i;
const kinds = ['event', 'entity', 'rule', 'knowledge'];
const tiers = ['short', 'mid', 'long'];
const limit = 20;
const invalid = { status: 400, code: 100001 };
const missing = { status: 200, code: 200001 };
const malformed = { status: 502, code: -1 };

// Project the fields used by the workspace. In particular, neither
// embeddings nor document storage paths belong in a browser response.
export function project({ memory, detail }) {
  const { id, kind, status, tier, source } = memory;
  const base = {
    id,
    kind,
    status,
    tier,
    source,
    createdAt: memory.created_at,
    updatedAt: memory.updated_at,
    lastUsedAt: memory.last_used_at,
    useCount: memory.use_count,
    importance: memory.importance,
    sourceTrust: memory.source_trust,
    decayDays: memory.decay_days,
  };
  if (detail.memory_id !== id || !tiers.includes(tier) || typeof source !== 'string') return;
  switch (kind) {
    case 'event':
      return {
        ...base,
        text: detail.content,
        context: detail.time_text ?? detail.time_range,
        timeText: detail.time_text ?? null,
        ...(detail.time_range && { timeRange: detail.time_range }),
      };
    case 'rule':
      return { ...base, text: detail.content, context: detail.condition };
    case 'knowledge':
      return {
        ...base,
        title: detail.title,
        text: detail.description,
        tags: Array.isArray(detail.tags)
          ? detail.tags.filter((tag) => typeof tag === 'string')
          : [],
      };
    case 'entity':
      if (detail.node_type === 'entity')
        return { ...base, title: detail.name, text: detail.entity_type };
      if (detail.node_type === 'attribute' && Object.hasOwn(detail, 'attr_value'))
        return {
          ...base,
          title: detail.attr_key,
          attribute: true,
          attrValue: detail.attr_value,
          text:
            typeof detail.attr_value === 'string'
              ? detail.attr_value
              : JSON.stringify(detail.attr_value),
        };
  }
}

const views = { person: 'entity', thing: 'entity', attribute: 'entity', timeline: 'event' };

function inView(row, view) {
  if (view === 'timeline') return row.kind === 'event';
  if (view === 'attribute') return row.kind === 'entity' && row.attribute;
  return (
    row.kind === 'entity' &&
    !row.attribute &&
    (row.text.trim().toLowerCase() === 'person') === (view === 'person')
  );
}

function eventTime(row) {
  const start = row.timeRange?.match(/^[[(]"?([^",]+)/)?.[1] ?? row.timeText;
  if (!start || !/^\d{4}-\d{2}-\d{2}(?:[T ]|$)/.test(start)) return null;
  const time = Date.parse(start);
  return Number.isFinite(time) ? time : null;
}

function orderTimeline(rows) {
  const timed = rows.map((row) => ({ row, time: eventTime(row) }));
  timed.sort((a, b) => (b.time ?? -Infinity) - (a.time ?? -Infinity));
  return timed.map(({ row }) => row);
}

// A channel is a scope, not a graph anchor. Load all members before filtering
// incident links: a peer can be on a later page, or outside this channel.
async function readChannelGraph(channel, request) {
  const size = 100;
  const query = new URLSearchParams({ channel });
  const members = new Map();
  let total;
  for (let page = 1; ; page++) {
    query.set('page', String(page));
    const result = await readMemoryPage(query, request, size);
    if (result.code !== 0) return result;
    const data = result.data;
    total ??= data.total;
    if (data.total !== total || data.items.length !== Math.min(size, total - members.size))
      return malformed;
    for (const row of data.items) {
      if (members.has(row.id)) return malformed;
      members.set(row.id, row);
    }
    if (members.size === total) break;
  }

  const ids = [...members.keys()];
  const edges = new Map();
  for (let offset = 0; offset < total; offset += size) {
    const batch = ids.slice(offset, offset + size);
    const result = await request('/api/app/memories/batch-get', {
      ids: batch,
      include_archived: false,
      include_links: true,
    });
    if (result.code !== 0) return result;
    const records = result.data?.items;
    if (!Array.isArray(records) || records.length !== batch.length) return malformed;
    for (const [i, record] of records.entries()) {
      if (record?.memory?.id !== batch[i] || !Array.isArray(record.links)) return malformed;
      for (const link of record.links) {
        if (link?.status !== 'active' || link.from_kind !== 'memory' || link.to_kind !== 'memory')
          continue;
        const { id, from_ref: from, to_ref: to, category, description } = link;
        if (!members.has(from) || !members.has(to)) continue;
        if (
          (from !== batch[i] && to !== batch[i]) ||
          !uuid.test(id) ||
          !['related', 'identity', 'attribute', 'evolution', 'membership'].includes(category) ||
          typeof description !== 'string'
        )
          return malformed;
        edges.set(id, { id, from, to, category, description });
      }
    }
  }
  return {
    status: 200,
    code: 0,
    data: { items: [...members.values()], edges: [...edges.values()], total, limit: total || size },
  };
}

export async function readMemories(params, request) {
  const view = params.get('view');
  if (view === null) return readMemoryPage(params, request, limit);
  if (view === 'graph') {
    const channel = params.get('channel');
    if (!channel || !validChannel(channel) || params.size !== 2) return invalid;
    return readChannelGraph(channel, request);
  }
  const page = params.get('page') ?? '1';
  if (
    !Object.hasOwn(views, view) ||
    !/^[1-9]\d{0,7}$/.test(page) ||
    params.has('kind') ||
    params.has('id')
  )
    return invalid;
  const query = new URLSearchParams(params);
  query.delete('view');
  query.set('kind', views[view]);
  const batchSize = 100;
  const rows = [];
  // The service filters by memory kind. Entity subtype and occurrence date
  // live in the details, so apply them before paginating the resulting view.
  for (let batch = 1; ; batch++) {
    query.set('page', String(batch));
    const result = await readMemoryPage(query, request, batchSize);
    if (result.code !== 0) return result;
    rows.push(...result.data.items.filter((row) => inView(row, view)));
    if (batch * batchSize >= result.data.total || !result.data.items.length) break;
  }
  const offset = (Number(page) - 1) * limit;
  const items = view === 'timeline' ? orderTimeline(rows) : rows;
  return {
    status: 200,
    code: 0,
    data: { items: items.slice(offset, offset + limit), total: items.length, limit },
  };
}

const validChannel = (channel) =>
  channel === null || (uuid.test(channel) && channel !== '00000000-0000-0000-0000-000000000000');

async function readMemoryPage(params, request, pageSize) {
  const channel = params.get('channel');
  if (!validChannel(channel) || (channel && params.has('id'))) return invalid;
  const status = params.get('status') ?? 'active';
  const kind = params.get('kind');
  const tier = params.get('tier');
  const page = params.get('page') ?? '1';
  const id = params.get('id');
  if (
    !['active', 'archived'].includes(status) ||
    (kind !== null && !kinds.includes(kind)) ||
    (tier !== null && !tiers.includes(tier)) ||
    !/^[1-9]\d{0,7}$/.test(page) ||
    (id !== null && !uuid.test(id))
  )
    return invalid;

  let total = 1;
  let ids = [id];
  if (!id) {
    const query = new URLSearchParams({ status, page, limit: String(pageSize) });
    if (kind) query.set('kind', kind);
    if (tier) query.set('tier', tier);
    if (channel) {
      const result = await request(`/api/app/channels/${channel}/memories?${query}`);
      if (result.code !== 0) return result;
      const { items, total } = result.data ?? {};
      if (
        !Number.isSafeInteger(total) ||
        total < 0 ||
        !Array.isArray(items) ||
        items.length > Math.min(pageSize, total) ||
        new Set(items.map((item) => item?.memory?.id)).size !== items.length
      )
        return malformed;
      return projectPage(items, { status, kind, tier, total, pageSize });
    }
    const result = await request(`/api/domain/memories?${query}`);
    if (result.code !== 0) return result;
    const { items, total: count } = result.data;
    if (
      !Number.isSafeInteger(count) ||
      count < 0 ||
      !Array.isArray(items) ||
      items.length > pageSize ||
      items.length > count
    )
      return malformed;
    total = count;
    ids = items.map((item) => item.id);
    if (new Set(ids).size !== ids.length || ids.some((key) => !uuid.test(key))) return malformed;
  }
  let details = [];
  if (ids.length) {
    const batch = await request('/api/app/memories/batch-get', {
      ids,
      include_archived: status === 'archived',
      include_links: false,
    });
    if (batch.code !== 0) return batch;
    details = batch.data?.items;
    if (!Array.isArray(details) || details.length !== ids.length) return malformed;
  }
  return projectPage(details, { status, kind, tier, total, ids, pageSize });
}

export async function searchMemories(params, { query, mode = 'keyword' } = {}, request) {
  const status = params.get('status') ?? 'active';
  const view = params.get('view');
  const kind = view === null ? params.get('kind') : views[view];
  const tier = params.get('tier');
  if (
    typeof query !== 'string' ||
    !query.trim() ||
    !['keyword', 'vector', 'hybrid'].includes(mode) ||
    !['active', 'all'].includes(status) ||
    params.has('page') ||
    params.has('id') ||
    (view !== null && (!Object.hasOwn(views, view) || params.has('kind'))) ||
    (kind !== null && !kinds.includes(kind)) ||
    (tier !== null && !tiers.includes(tier))
  )
    return invalid;
  const channel = params.get('channel');
  if (!validChannel(channel)) return invalid;
  const result = await request('/api/app/memories/search', {
    ...(channel && { channel_id: channel }),
    mode,
    query: query.trim(),
    top_k: limit,
    include_archived: status === 'all',
    ...(kind && { kinds: [kind] }),
    ...(view && kind === 'entity' && { entity_view: view }),
    ...(tier && { tiers: [tier] }),
  });
  if (result.code !== 0) {
    const { status, code, error } = result;
    return { status, code, data: error?.stage === 'embedding' ? { reason: 'embedding' } : null };
  }
  const details = result.data?.items;
  if (
    !Array.isArray(details) ||
    details.length > limit ||
    new Set(details.map((item) => item.memory.id)).size !== details.length
  )
    return malformed;
  // Only the returned top-k is available; total_candidates is not a page count.
  const page = projectPage(details, { status, kind, tier, total: details.length });
  if (view === null || page.code !== 0) return page;
  const rows = page.data.items.filter((row) => inView(row, view));
  page.data.items = view === 'timeline' ? orderTimeline(rows) : rows;
  page.data.total = rows.length;
  return page;
}

export function projectPage(details, { status, kind, tier, total, ids, pageSize = limit }) {
  const items = [];
  // Batch-get guarantees request order. Search already provides ranked details.
  for (const [i, item] of details.entries()) {
    const row = project(item);
    if (
      !row ||
      !uuid.test(row.id) ||
      !['active', 'archived'].includes(row.status) ||
      (ids && row.id !== ids[i]) ||
      (row.text != null && typeof row.text !== 'string') ||
      (row.timeText != null && typeof row.timeText !== 'string') ||
      (row.timeRange != null && typeof row.timeRange !== 'string') ||
      (row.context != null && typeof row.context !== 'string') ||
      (['event', 'rule'].includes(row.kind)
        ? !row.text
        : typeof row.title !== 'string' || !row.title)
    )
      return malformed;
    if (
      (status !== 'all' && row.status !== status) ||
      (kind && row.kind !== kind) ||
      (tier && row.tier !== tier)
    )
      return missing;
    items.push({ ...row, text: row.text ?? '' });
  }
  return { status: 200, code: 0, data: { items, total, limit: pageSize } };
}

const writeFields = {
  event: ['content', 'time_text'],
  rule: ['content', 'condition'],
  entity: ['name', 'entity_type'],
  attribute: ['attr_key', 'attr_value'],
};

// JSON is decoded by the WebUI at both ends; reject values that would serialize
// as null (overflow) or that are outside the safe integer range.
function validAttr(value) {
  const stack = [value];
  while (stack.length) {
    const item = stack.pop();
    if (item === null || typeof item === 'boolean') continue;
    if (typeof item === 'string' && !item.includes('\0')) continue;
    if (
      typeof item === 'number' &&
      Number.isFinite(item) &&
      (!Number.isInteger(item) || Number.isSafeInteger(item))
    )
      continue;
    if (item && typeof item === 'object') {
      for (const [key, child] of Object.entries(item)) {
        if (key.includes('\0')) return false;
        stack.push(child);
      }
      continue;
    }
    return false;
  }
  return true;
}

function validWrite(input) {
  if (!input || Object.keys(input).some((k) => !['kind', 'id', 'changes'].includes(k)))
    return false;
  const { kind, id, changes } = input;
  if (
    typeof kind !== 'string' ||
    !Object.hasOwn(writeFields, kind) ||
    !changes ||
    typeof changes !== 'object' ||
    Array.isArray(changes)
  )
    return false;
  const fields = Object.keys(changes);
  const [primary, extra] = writeFields[kind];
  const node = kind === 'entity' || kind === 'attribute';
  const text = (value) => typeof value === 'string' && value.trim() && !value.includes('\0');
  if (
    !fields.length ||
    (primary in changes && !text(changes[primary])) ||
    (extra in changes &&
      (kind === 'attribute'
        ? !validAttr(changes[extra])
        : (node || changes[extra] !== null) && !text(changes[extra])))
  )
    return false;
  if (id !== undefined) {
    if (typeof id !== 'string' || !uuid.test(id)) return false;
    // Never combine lifecycle changes with edits, and never accept deletion here.
    if ('status' in changes)
      return fields.length === 1 && ['active', 'archived'].includes(changes.status);
    return fields.every((k) => k === primary || k === extra);
  }
  const { importance, source_trust, decay_days } = changes;
  return (
    fields.every((k) => [primary, extra, 'importance', 'source_trust', 'decay_days'].includes(k)) &&
    text(changes[primary]) &&
    (!node || Object.hasOwn(changes, extra)) &&
    [importance, source_trust].every((v) => Number.isFinite(v) && v >= 0 && v <= 1) &&
    (decay_days === null ||
      (Number.isSafeInteger(decay_days) && decay_days > 0 && decay_days <= 2147483647))
  );
}

function matchesWrite(row, kind, changes) {
  const [primary, extra] = writeFields[kind];
  const node = kind === 'entity' || kind === 'attribute';
  if (node && !!row.attribute !== (kind === 'attribute')) return false;
  const value =
    kind === 'attribute'
      ? row.attrValue
      : kind === 'entity'
        ? row.text
        : ((kind === 'event' ? row.timeText : row.context) ?? null);
  return (
    (!(primary in changes) || (node ? row.title : row.text) === changes[primary]) &&
    (!(extra in changes) || isDeepStrictEqual(value, changes[extra]))
  );
}

// A failed read after a successful mutation must never invite a second POST.
export async function writeMemory(input, request) {
  if (!validWrite(input)) return { ...invalid, data: { outcome: 'rejected' } };
  const { kind, id, changes } = input;
  const node = kind === 'entity' || kind === 'attribute';
  const memoryKind = node ? 'entity' : kind;
  const path = `/api/app/${node ? 'entities' : `${kind}s`}`;
  const fields = { ...changes };
  // PostgreSQL updates these names after trimming; use the same value on create and read-back.
  if (node) {
    for (const field of ['name', 'entity_type', 'attr_key']) {
      if (field in fields) fields[field] = fields[field].trim();
    }
  }
  let result;
  try {
    result = await request(
      id ? `${path}/${id}` : path,
      id ? fields : { ...fields, source: 'manual', ...(node && { node_type: kind, tier: 'long' }) },
      id ? 'PATCH' : 'POST',
    );
  } catch {
    return { ...malformed, data: { outcome: 'unknown', id } };
  }
  const { code, status, error, data } = result;
  if (code !== 0) {
    const committed = error?.pg_outcome === 'committed';
    const ids = committed ? error.memory_ids : error?.ids;
    const key =
      Array.isArray(ids) && typeof ids[0] === 'string' && uuid.test(ids[0]) ? ids[0] : undefined;
    const rejected =
      ['not_applied', 'rolled_back'].includes(error?.outcome) ||
      (status >= 400 && status < 500 && [200001, 200002, 200003, 200004, 200005].includes(code));
    return {
      status,
      code,
      data: {
        outcome: committed ? 'graph' : rejected ? 'rejected' : 'unknown',
        id: id ?? key,
        ...(rejected && !committed && error?.stage === 'embedding' && { reason: 'embedding' }),
      },
    };
  }
  const memory = data?.memory;
  const key = memory?.id;
  if (typeof key !== 'string' || !uuid.test(key) || (id && key !== id))
    return { ...malformed, data: { outcome: 'unknown', id } };
  const unverified = { ...malformed, data: { outcome: 'unverified', id: key } };
  if (
    memory.kind !== memoryKind ||
    !['active', 'archived'].includes(memory.status) ||
    (changes.status && memory.status !== changes.status) ||
    (!id && memory.status !== 'active')
  )
    return unverified;
  try {
    const check = await readMemories(
      new URLSearchParams({ id: key, kind: memoryKind, status: memory.status }),
      request,
    );
    const row = check.data?.items?.[0];
    if (check.code !== 0 || !row || !matchesWrite(row, kind, fields)) return unverified;
    return { status: 200, code: 0, data: { outcome: 'saved', id: key, status: row.status } };
  } catch {
    return unverified;
  }
}
