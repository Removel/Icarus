import { Blob } from 'node:buffer';
import { URLSearchParams } from 'node:url';
import { readMemoryDetail } from './memory-details.mjs';
import { readMemories, uuid } from './memories.mjs';

function failure(outcome, id, status = 502, code = -1, reason) {
  return { status, code, data: { outcome, id, reason } };
}

const maxBytes = 64 * 1024;
const validText = (text, max) =>
  typeof text === 'string' && text.trim() && text.length <= max && !text.includes('\0');
const validScore = (score) => Number.isFinite(score) && score >= 0 && score <= 1;

export async function writeKnowledge(input, request) {
  const {
    id,
    title,
    description,
    filename,
    content,
    importance,
    source_trust: sourceTrust,
  } = input ?? {};
  const replacing = id !== undefined;
  const allowed = replacing
    ? ['id', 'filename', 'content']
    : ['title', 'description', 'filename', 'content', 'importance', 'source_trust'];
  if (
    !input ||
    Object.keys(input).some((key) => !allowed.includes(key)) ||
    !validText(filename, 180) ||
    !/^[\p{L}\p{N}][\p{L}\p{N} _.()-]*\.(?:md|markdown|txt)$/iu.test(filename) ||
    !validText(content, maxBytes) ||
    Buffer.byteLength(content, 'utf8') > maxBytes ||
    (replacing
      ? typeof id !== 'string' || !uuid.test(id)
      : !validText(title, 180) ||
        !validText(description, 4000) ||
        !validScore(importance) ||
        !validScore(sourceTrust))
  )
    return failure('rejected', undefined, 400, 100001);

  // Only active knowledge can be replaced from this UI.
  if (replacing) {
    try {
      const existing = await readMemories(new URLSearchParams({ id, kind: 'knowledge' }), request);
      if (existing.code !== 0) return failure('rejected', id, existing.status, existing.code);
    } catch {
      return failure('rejected', id);
    }
  }
  const body = new globalThis.FormData();
  if (!replacing) {
    body.set(
      'metadata',
      JSON.stringify({
        title: title.trim(),
        description: description.trim(),
        importance,
        source_trust: sourceTrust,
        source: 'manual',
        decay_days: null,
      }),
    );
  }
  body.set('file', new Blob([content], { type: 'text/plain;charset=utf-8' }), filename);
  let result;
  try {
    result = await request(
      replacing ? `/api/app/knowledge/${id}` : '/api/app/knowledge',
      body,
      replacing ? 'PATCH' : 'POST',
    );
  } catch {
    return failure('unknown', id);
  }
  const { status, code, data, error } = result;
  if (code !== 0) {
    const committed = error?.pg_outcome === 'committed';
    const key = (committed ? error?.memory_ids : error?.ids)?.[0];
    const rejected =
      ['not_applied', 'rolled_back'].includes(error?.outcome) || (status >= 400 && status < 500);
    return failure(
      committed ? 'graph' : rejected ? 'rejected' : 'unknown',
      id ?? (typeof key === 'string' && uuid.test(key) ? key : undefined),
      status,
      code,
      rejected && !committed && error?.stage === 'embedding' ? 'embedding' : undefined,
    );
  }
  const record = data?.memory;
  const key = record?.id;
  if (typeof key !== 'string' || !uuid.test(key) || (replacing && key !== id))
    return failure('unknown', id);
  if (record.kind !== 'knowledge' || record.status !== 'active') return failure('unverified', key);
  try {
    const params = new URLSearchParams({ id: key, status: 'active', section: 'content' });
    const check = await readMemoryDetail(params, request);
    if (check.code !== 0 || check.data.content !== content) return failure('unverified', key);
    if (!replacing) {
      const detail = await readMemories(
        new URLSearchParams({ id: key, kind: 'knowledge' }),
        request,
      );
      const row = detail.data?.items?.[0];
      if (detail.code !== 0 || row?.title !== title.trim() || row?.text !== description.trim())
        return failure('unverified', key);
    }
    return { status: 200, code: 0, data: { outcome: 'saved', status: 'active', id: key } };
  } catch {
    return failure('unverified', key);
  }
}
