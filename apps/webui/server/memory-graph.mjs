import { project, uuid } from './memories.mjs';

const endpointKinds = ['memory', 'channel'];
const categories = ['related', 'identity', 'attribute', 'evolution', 'membership'];
const invalid = { status: 400, code: 100001 };
const malformed = { status: 502, code: -1 };
const key = (kind, id) => `${kind}:${id}`;
const validID = (value) =>
  typeof value === 'string' && uuid.test(value) && value !== '00000000-0000-0000-0000-000000000000';

export async function readMemoryGraph(params, request) {
  const section = params.get('section');
  const id = params.get('id')?.toLowerCase();
  const kind = params.get('kind') ?? 'memory';
  const direction = params.get('direction') ?? 'both';
  const depth = params.get('depth') ?? '1';
  const category = params.get('category');
  const archived = params.get('status') === 'archived';
  const evolution = section === 'evolution';
  if (
    !validID(id) ||
    !endpointKinds.includes(kind) ||
    !/^(?:[1-9]|10)$/.test(depth) ||
    (params.has('status') && params.get('status') !== 'archived') ||
    (evolution
      ? kind !== 'memory' ||
        category !== null ||
        !['both', 'forward', 'backward'].includes(direction)
      : archived ||
        Number(depth) > 3 ||
        !['both', 'out', 'in'].includes(direction) ||
        (category !== null && !categories.includes(category)))
  )
    return invalid;

  const result = await request(
    `/api/app/memories/search/${evolution ? 'evolution' : 'links'}`,
    evolution
      ? { memory_id: id, direction, max_depth: Number(depth), include_archived: archived }
      : {
          anchor_kind: kind,
          anchor_id: id,
          direction,
          depth: Number(depth),
          limit: 50,
          ...(category && { categories: [category] }),
        },
  );
  if (result.code !== 0) return result;
  const data = result.data;
  const rawNodes = evolution ? data?.nodes : data?.neighbors;
  if (
    (evolution ? data?.root_id !== id : data?.anchor_id !== id || data?.anchor_kind !== kind) ||
    typeof data.truncated !== 'boolean' ||
    !Array.isArray(rawNodes) ||
    rawNodes.length > (evolution ? 100 : 50) ||
    !Array.isArray(data.edges)
  )
    return malformed;

  const anchor = key(kind, id);
  const nodes = new Map(evolution ? [] : [[anchor, { id, kind, depth: 0, label: '' }]]);
  for (const node of rawNodes) {
    const nodeKind = evolution ? 'memory' : node?.kind;
    if (
      !endpointKinds.includes(nodeKind) ||
      !Number.isInteger(node?.depth) ||
      Math.abs(node.depth) > Number(depth) ||
      (!evolution && node.depth < 1)
    )
      return malformed;
    const row = nodeKind === 'memory' && node.memory && node.detail ? project(node) : undefined;
    const record = nodeKind === 'memory' ? row : node.channel;
    const label = nodeKind === 'memory' ? (row?.title ?? row?.text) : record?.name;
    if (
      !validID(record?.id) ||
      typeof label !== 'string' ||
      !(archived ? ['active', 'archived'] : ['active']).includes(record.status)
    )
      return malformed;
    const nodeKey = key(nodeKind, record.id);
    if (nodes.has(nodeKey) || (evolution && (node.depth === 0) !== (nodeKey === anchor)))
      return malformed;
    nodes.set(nodeKey, {
      id: record.id,
      kind: nodeKind,
      depth: node.depth,
      label: Array.from(label).slice(0, 100).join(''),
      status: record.status,
    });
  }
  if (!nodes.has(anchor)) return malformed;
  const seen = new Set();
  const edges = [];
  for (const edge of data.edges) {
    if (
      !validID(edge?.id) ||
      seen.has(edge.id) ||
      typeof edge.description !== 'string' ||
      (!evolution &&
        (edge.status !== 'active' ||
          !categories.includes(edge.category) ||
          (category !== null && edge.category !== category)))
    )
      return malformed;
    const from = key(evolution ? 'memory' : edge.from_kind, edge.from_ref);
    const to = key(evolution ? 'memory' : edge.to_kind, edge.to_ref);
    if (!nodes.has(from) || !nodes.has(to)) return malformed;
    seen.add(edge.id);
    edges.push({
      id: edge.id,
      from,
      to,
      category: evolution ? 'evolution' : edge.category,
      description: edge.description,
    });
  }
  return {
    status: 200,
    code: 0,
    data: { anchor, truncated: data.truncated, nodes: [...nodes.values()], edges },
  };
}
