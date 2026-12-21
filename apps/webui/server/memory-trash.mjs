import { URLSearchParams } from 'node:url';
import { readMemories, uuid } from './memories.mjs';

const paths = { event: 'events', rule: 'rules', entity: 'entities', knowledge: 'knowledge' };
const limit = 20;
const invalid = { status: 400, code: 100001 };
const malformed = { status: 502, code: -1 };
const missing = { status: 200, code: 200001 };
const validID = (value) =>
  typeof value === 'string' && uuid.test(value) && value !== '00000000-0000-0000-0000-000000000000';
const validPage = (value) => typeof value === 'string' && /^[1-9]\d{0,7}$/.test(value);

export async function readTrash(params, request) {
  const page = params.get('page') ?? '1';
  const topics = params.get('section') === 'topics';
  if (
    !validPage(page) ||
    [...params.keys()].some(
      (key) => !['status', 'page', 'section'].includes(key) || params.getAll(key).length !== 1,
    ) ||
    (params.has('section') && !topics)
  )
    return invalid;
  const query = new URLSearchParams({ status: 'deleted', page, limit: String(limit) });
  const result = await request(`/api/domain/${topics ? 'channels' : 'memories'}?${query}`);
  if (result.code !== 0) return result;
  const { items, total } = result.data ?? {};
  if (
    !Number.isSafeInteger(total) ||
    !Array.isArray(items) ||
    total < items.length ||
    items.length > limit ||
    new Set(items.map((item) => item?.id)).size !== items.length ||
    items.some(
      (item) =>
        !validID(item?.id) ||
        item.status !== 'deleted' ||
        (topics
          ? typeof item.name !== 'string' || typeof item.description !== 'string'
          : !Object.hasOwn(paths, item.kind) ||
            !['short', 'mid', 'long'].includes(item.tier) ||
            typeof item.source !== 'string'),
    )
  )
    return malformed;
  return {
    status: 200,
    code: 0,
    data: {
      total,
      limit,
      items: topics
        ? items.map(({ id, name, description }) => ({ id, name, description }))
        : items.map(({ id, kind, tier, source }) => ({ id, kind, tier, source })),
    },
  };
}

export async function changeMemoryLifecycle(input, request) {
  const { action, id, ids, page } = input;
  const topics = input.kind === 'topic-trash';
  const restore = action === 'restore';
  const hard = action === 'hard-delete';
  const failure = ({ status, code }, outcome) => ({ status, code, data: { id, outcome } });
  if (
    (hard
      ? id !== undefined ||
        !Array.isArray(ids) ||
        !ids.length ||
        ids.length > limit ||
        !ids.every(validID) ||
        new Set(ids).size !== ids.length
      : ids !== undefined || !validID(id)) ||
    !(topics ? ['restore', 'hard-delete'] : ['delete', 'restore', 'hard-delete']).includes(
      action,
    ) ||
    Object.keys(input).some((key) => !['kind', 'action', 'id', 'ids', 'page'].includes(key)) ||
    (restore || hard ? !validPage(page) : page !== undefined)
  )
    return { ...invalid, data: { outcome: 'rejected' } };

  const affected = hard ? ids : [id];
  let restorePath;
  if (restore || hard) {
    // The backend only exposes deleted status through the paged metadata list.
    try {
      const current = await readTrash(
        new URLSearchParams({ page, ...(topics && { section: 'topics' }) }),
        request,
      );
      if (current.code !== 0) return failure(current, 'rejected');
      const rows = new Map(current.data.items.map((item) => [item.id, item]));
      if (!affected.every((key) => rows.has(key))) return failure(missing, 'rejected');
      if (restore) restorePath = topics ? 'channels' : paths[rows.get(id).kind];
    } catch {
      return failure(malformed, 'rejected');
    }
  }

  let result;
  try {
    if (restore) {
      result = await request(`/api/app/${restorePath}/${id}`, { status: 'active' }, 'PATCH');
    } else {
      const resource = topics ? 'channels' : 'memories';
      const batch = affected.length > 1;
      result = await request(
        `/api/app/${resource}/${batch ? 'batch' : affected[0]}${hard ? '/hard' : ''}`,
        batch ? { ids: affected } : undefined,
        'DELETE',
      );
    }
  } catch {
    return failure(malformed, 'unknown');
  }
  if (result.code !== 0) {
    const { status, code, error } = result;
    return failure(
      result,
      error?.pg_outcome === 'committed'
        ? 'graph'
        : ['not_applied', 'rolled_back'].includes(error?.outcome) ||
            (topics && [100004, 100005].includes(code)) ||
            (status >= 400 &&
              status < 500 &&
              [401, 403, 404, 200001, 200002, 200003, 200004, 200005].includes(code))
          ? 'rejected'
          : 'unknown',
    );
  }
  if (restore) {
    if (topics) {
      const channel = result.data?.channel;
      if (channel?.id !== id || channel.status !== 'active')
        return failure(malformed, 'unverified');
      return { status: 200, code: 0, data: { id, outcome: 'saved' } };
    }
    if (result.data?.memory?.id !== id || result.data.memory.status !== 'active')
      return failure(malformed, 'unverified');
    try {
      const verified = await readMemories(new URLSearchParams({ id }), request);
      if (verified.code === 0) return { status: 200, code: 0, data: { id, outcome: 'saved' } };
    } catch {
      // The mutation may have succeeded even when its read-back fails.
    }
    return failure(malformed, 'unverified');
  }

  const {
    deleted_ids: deleted,
    cascaded_link_ids: cascaded,
    broken_evolution_links: broken,
  } = result.data ?? {};
  if (
    !Array.isArray(deleted) ||
    deleted.length !== affected.length ||
    !affected.every((key) => deleted.includes(key)) ||
    !Array.isArray(cascaded) ||
    !cascaded.every(validID) ||
    !Array.isArray(broken) ||
    broken.some(
      (edge) =>
        !validID(edge?.id) ||
        !cascaded.includes(edge.id) ||
        !validID(edge.from_ref) ||
        !validID(edge.to_ref) ||
        typeof edge.description !== 'string',
    )
  )
    return failure(malformed, 'unverified');
  return {
    status: 200,
    code: 0,
    data: {
      id,
      outcome: 'saved',
      cascaded,
      broken: broken.map(({ id, from_ref, to_ref, description }) => ({
        id,
        from: from_ref,
        to: to_ref,
        description,
      })),
    },
  };
}
