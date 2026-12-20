import { URLSearchParams } from 'node:url';
import { projectPage, uuid } from './memories.mjs';
import { readMemoryGraph } from './memory-graph.mjs';

const validID = (value) =>
  typeof value === 'string' && uuid.test(value) && value !== '00000000-0000-0000-0000-000000000000';
const invalid = { status: 400, code: 100001 };
const malformed = { status: 502, code: -1 };
const notFound = { status: 200, code: 200001 };
const ok = (data) => ({ status: 200, code: 0, data });

async function readTopics(params, request) {
  const page = params.get('page') ?? '1';
  if (!/^[1-9]\d{0,7}$/.test(page) || params.size !== (params.has('page') ? 2 : 1)) return invalid;
  const limit = 20;
  const result = await request(`/api/domain/channels?status=active&page=${page}&limit=${limit}`);
  if (result.code !== 0) return result;
  const { items, total } = result.data ?? {};
  if (
    !Number.isSafeInteger(total) ||
    !Array.isArray(items) ||
    items.length > Math.min(limit, total) ||
    items.some(
      (item) =>
        !validID(item?.id) ||
        item.status !== 'active' ||
        typeof item.name !== 'string' ||
        typeof item.description !== 'string',
    )
  )
    return malformed;
  return ok({
    total,
    limit,
    items: items.map(({ id, name, description }) => ({ id, name, description })),
  });
}

export async function writeTopic(input, request) {
  const { id, action, name, description } = input;
  const remove = action === 'delete';
  const create = action === 'create';
  const validText = (value) => typeof value === 'string' && value.trim() && !value.includes('\0');
  if (
    !['create', 'edit', 'delete'].includes(action) ||
    (create ? id !== undefined : !validID(id)) ||
    (remove
      ? name !== undefined || description !== undefined
      : (name === undefined && description === undefined) ||
        ((create || name !== undefined) && !validText(name)) ||
        ((create || description !== undefined) && !validText(description))) ||
    Object.keys(input).some((key) => !['kind', 'action', 'id', 'name', 'description'].includes(key))
  )
    return { ...invalid, data: { outcome: 'rejected' } };
  const path = '/api/app/channels' + (id ? '/' + id : '');
  const result = await request(
    path,
    remove
      ? undefined
      : {
          ...(name !== undefined && { name: name.trim() }),
          ...(description !== undefined && { description: description.trim() }),
        },
    remove ? 'DELETE' : id ? 'PATCH' : 'POST',
  );
  if (result.code !== 0) {
    const { error, status, code } = result;
    const outcome =
      error?.pg_outcome === 'committed'
        ? 'graph'
        : [100001, 100002, 100003, 100004, 100005, 200001, 401, 403, 404].includes(code)
          ? 'rejected'
          : 'unknown';
    return { status, code, data: { outcome } };
  }
  const saved = result.data?.channel;
  const deleted = result.data?.deleted_ids;
  if (
    remove
      ? Array.isArray(deleted) && deleted.length === 1 && deleted[0] === id
      : validID(saved?.id) && (!id || saved.id === id)
  )
    return ok({ outcome: 'saved', id: id ?? saved.id });
  return { ...malformed, data: { outcome: 'unverified' } };
}

async function readBatch(ids, includeArchived, includeLinks, request) {
  const result = await request('/api/app/memories/batch-get', {
    ids,
    include_archived: includeArchived,
    include_links: includeLinks,
  });
  if (result.code !== 0) return result;
  const items = result.data?.items;
  if (!Array.isArray(items) || items.length !== ids.length) return malformed;
  const page = projectPage(items, {
    status: includeArchived ? 'all' : 'active',
    total: ids.length,
    ids,
  });
  if (page.code !== 0) return page;
  return ok({ rows: page.data.items, items });
}

async function entityLinks(id, includeArchived, request) {
  const result = await readBatch([id], includeArchived, true, request);
  if (result.code !== 0) return result;
  const [owner] = result.data.rows;
  if (owner.kind !== 'entity' || owner.attribute) return notFound;
  const links = result.data.items[0].links;
  if (!Array.isArray(links)) return malformed;
  const edges = links.filter(
    (link) =>
      link?.category === 'attribute' &&
      link.status === 'active' &&
      link.from_kind === 'memory' &&
      link.to_kind === 'memory' &&
      link.from_ref === id,
  );
  if (edges.some((edge) => !validID(edge.id) || !validID(edge.to_ref) || edge.to_ref === id))
    return malformed;
  return ok({ owner, edges });
}

// Read direct incident links from PG, not the top-N graph. Resolve only the
// endpoints displayed in the drawer and never forward raw memory/link records.
async function readConnections(id, archived, request) {
  const owner = await readBatch([id], archived, true, request);
  if (owner.code !== 0) return owner;
  const links = owner.data.items[0].links;
  if (!Array.isArray(links)) return malformed;
  const edges = [];
  for (const link of links) {
    if (link?.status !== 'active') continue;
    const outgoing = link.from_kind === 'memory' && link.from_ref === id;
    if (!outgoing && !(link.to_kind === 'memory' && link.to_ref === id)) return malformed;
    const kind = outgoing ? link.to_kind : link.from_kind;
    const peer = outgoing ? link.to_ref : link.from_ref;
    if (!['memory', 'channel'].includes(kind) || !validID(peer) || !validID(link.id))
      return malformed;
    edges.push({
      id: peer,
      kind,
      category: link.category,
      direction: outgoing ? 'out' : 'in',
      description: typeof link.description === 'string' ? link.description : '',
    });
  }
  const topics = [];
  const related = [];
  for (const kind of ['channel', 'memory']) {
    const group = edges.filter((edge) => edge.kind === kind);
    const ids = [...new Set(group.map((edge) => edge.id))];
    const labels = new Map();
    for (let i = 0; i < ids.length; i += 100) {
      const chunk = ids.slice(i, i + 100);
      if (kind === 'channel') {
        const query = new URLSearchParams(chunk.map((key) => ['ids', key]));
        const result = await request(`/api/domain/channels?${query}`);
        if (result.code !== 0) return result;
        if (!Array.isArray(result.data?.items)) return malformed;
        for (const item of result.data.items) {
          if (
            !chunk.includes(item?.id) ||
            typeof item.name !== 'string' ||
            item.status !== 'active'
          )
            return malformed;
          labels.set(item.id, { label: item.name, status: item.status });
        }
      } else {
        const result = await readBatch(chunk, true, false, request);
        if (result.code !== 0) return result;
        for (const row of result.data.rows)
          labels.set(row.id, { label: row.title || row.text, status: row.status });
      }
    }
    for (const edge of group) {
      const peer = labels.get(edge.id);
      if (kind === 'channel' && edge.category === 'membership' && edge.direction === 'out') {
        // The batch lookup only resolves active topics; the membership may still exist.
        topics.push({ id: edge.id, name: peer?.label ?? null });
      } else if (peer) related.push({ ...edge, ...peer });
    }
  }
  return ok({ topics, related });
}

export async function readMemoryDetail(params, request) {
  const id = params.get('id');
  const section = params.get('section');
  if (section === 'topics') return readTopics(params, request);
  if (section === 'graph' || section === 'evolution') return readMemoryGraph(params, request);
  const status = params.get('status');
  if (
    !validID(id) ||
    !['attributes', 'content', 'connections'].includes(section) ||
    !['active', 'archived'].includes(status) ||
    params.size !== 3
  )
    return invalid;
  const archived = status === 'archived';
  if (section === 'connections') return readConnections(id, archived, request);
  if (section === 'content') {
    const result = await request(`/api/app/knowledge/${id}/content?include_archived=${archived}`);
    if (result.code !== 0) return result;
    const data = result.data;
    if (data?.memory_id !== id || typeof data.content !== 'string') return malformed;
    return ok({ content: data.content });
  }

  const result = await entityLinks(id, archived, request);
  if (result.code !== 0) return result;
  const { owner, edges } = result.data;
  if (owner.status !== status) return notFound;
  const ids = [...new Set(edges.map((edge) => edge.to_ref))];
  const attributes = [];
  // An archived attribute may still have an active edge. Show it as archived, not as absent.
  for (let i = 0; i < ids.length; i += 100) {
    const chunk = await readBatch(ids.slice(i, i + 100), true, false, request);
    if (chunk.code !== 0) return chunk;
    for (const row of chunk.data.rows) {
      if (row.kind === 'entity' && row.attribute) {
        attributes.push({ id: row.id, title: row.title, text: row.text, status: row.status });
      }
    }
  }
  return ok({ attributes });
}

export async function writeAttributeLink(input, request) {
  const rejected = (result) => ({ ...result, data: { outcome: 'rejected' } });
  const { action, entityId, attributeId } = input;
  if (
    !['attach', 'detach'].includes(action) ||
    !validID(entityId) ||
    !validID(attributeId) ||
    entityId === attributeId ||
    Object.keys(input).some((key) => !['kind', 'action', 'entityId', 'attributeId'].includes(key))
  )
    return rejected(invalid);

  const attach = action === 'attach';
  let current;
  let target;
  try {
    current = await entityLinks(entityId, false, request);
    if (current.code !== 0) return rejected(current);
    target = await readBatch([attributeId], !attach, false, request);
    if (target.code !== 0) return rejected(target);
  } catch {
    // No write was attempted.
    return rejected(malformed);
  }
  const [attribute] = target.data.rows;
  if (attribute.kind !== 'entity' || !attribute.attribute) return rejected(notFound);
  const edges = current.data.edges.filter((edge) => edge.to_ref === attributeId);
  if (edges.length > 1) return rejected(malformed);
  if (attach === !!edges.length) return ok({ outcome: 'saved' });

  let result;
  try {
    result = attach
      ? await request('/api/app/links', {
          from_kind: 'memory',
          from_ref: entityId,
          to_kind: 'memory',
          to_ref: attributeId,
          category: 'attribute',
          description: '实体属性',
          source: 'manual',
        })
      : await request(`/api/app/links/${edges[0].id}`, undefined, 'DELETE');
  } catch {
    return { ...malformed, data: { outcome: 'unknown' } };
  }
  if (result.code !== 0) {
    const outcome =
      result.error?.pg_outcome === 'committed'
        ? 'graph'
        : ['not_applied', 'rolled_back'].includes(result.error?.outcome) ||
            (result.status >= 400 && result.status < 500)
          ? 'rejected'
          : 'unknown';
    return { status: result.status, code: result.code, data: { outcome } };
  }

  try {
    const verified = await entityLinks(entityId, false, request);
    if (verified.code === 0) {
      const found = verified.data.edges.find((edge) => edge.to_ref === attributeId);
      if (
        attach
          ? found && found.id === result.data?.link?.id
          : !found && result.data?.deleted_ids?.includes(edges[0].id)
      )
        return ok({ outcome: 'saved' });
    }
  } catch {
    // A successful but unverifiable mutation must not be replayed.
  }
  return { ...malformed, data: { outcome: 'unverified' } };
}
