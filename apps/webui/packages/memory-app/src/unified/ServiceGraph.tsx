import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type WheelEvent as ReactWheelEvent,
} from 'react';
import { ChevronDown, ChevronRight, Focus, Loader2, Minus, Plus, RotateCcw } from 'lucide-react';
import { navigate, WorkspaceLink } from '@icarus/ui';
import type { MemoryReader } from './ServiceMemories';
import {
  graphPath,
  memoryRoot as memories,
  topicLink,
  topicListLink,
  topicName,
} from './navigation';

const categories = {
  related: '相关',
  identity: '同一身份',
  attribute: '属性',
  evolution: '演化',
  membership: '主题归属',
} as const;

const categoryColors: Record<keyof typeof categories, string> = {
  related: 'var(--cat-object)',
  identity: 'var(--cat-person)',
  attribute: 'var(--cat-knowledge)',
  evolution: 'var(--cat-event)',
  membership: 'var(--cat-rule)',
};
type Node = {
  id: string;
  kind: 'memory' | 'channel';
  depth: number;
  label: string;
  status?: 'active' | 'archived';
};
type Graph = {
  anchor: string;
  truncated: boolean;
  nodes: Node[];
  edges: {
    id: string;
    from: string;
    to: string;
    category: keyof typeof categories;
    description: string;
  }[];
};

export function graphLink(id: string, kind = 'memory', status = 'active', evolution = false) {
  const params = new URLSearchParams({ id, kind });
  if (evolution || status === 'archived') params.set('section', 'evolution');
  if (status === 'archived') params.set('status', status);
  return `${graphPath}?${params}`;
}

export default function ServiceGraph({
  params,
  read,
  channelName,
}: {
  params: URLSearchParams;
  read: MemoryReader;
  channelName?: string;
}) {
  const id = params.get('id');
  const kind = params.get('kind') ?? 'memory';
  const archived = params.get('status') === 'archived';
  const evolution = params.get('section') === 'evolution' || archived;
  const section = evolution ? 'evolution' : 'graph';
  const direction = params.get('direction') ?? 'both';
  const depth = params.get('depth') ?? '1';
  const category = params.get('category') ?? '';
  const query = new URLSearchParams({ section, kind, direction, depth });
  if (id) query.set('id', id);
  if (category) query.set('category', category);
  if (archived) query.set('status', 'archived');
  function filter(key: string, value: string) {
    const next = new URLSearchParams(query);
    if (value) next.set(key, value);
    else next.delete(key);
    navigate(`${graphPath}?${next}`, true);
  }

  return (
    <>
      <div className="a-row">
        <h1>关系图谱</h1>
        {id && kind === 'channel' && (
          <WorkspaceLink className="a-secondary" href={topicListLink(id)}>
            查看主题全部记忆
          </WorkspaceLink>
        )}
        {id && kind === 'memory' && (
          <div className="a-row-actions">
            <WorkspaceLink
              className="a-secondary"
              href={`${memories}?${new URLSearchParams({ id, status: archived ? 'archived' : 'active' })}`}
            >
              打开中心记忆
            </WorkspaceLink>
            {!archived && (
              <WorkspaceLink
                className="a-secondary"
                href={graphLink(id, kind, 'active', !evolution)}
              >
                {evolution ? '查看关系邻居' : '查看演化链'}
              </WorkspaceLink>
            )}
          </div>
        )}
      </div>
      {!id ? (
        <div className="a-note a-graph-empty">
          <p>
            在任意记忆详情中点击「查看关系图谱」或「查看演化链」，即可从该记忆出发浏览关联网络。
          </p>
          <WorkspaceLink className="a-secondary" href={memories}>
            浏览全部记忆
          </WorkspaceLink>
        </div>
      ) : (
        <>
          <div className="a-row a-graph-bar">
            <h2>{evolution ? '演化链' : '关系邻居'}</h2>
            <span className="a-pill a-pill-info">{evolution ? '演化视图' : '邻居视图'}</span>
          </div>
          <div className="a-finder a-service-filters">
            <label>
              方向
              <span className="a-select">
                <select
                  value={direction}
                  onChange={(event) => filter('direction', event.target.value)}
                >
                  <option value="both">双向</option>
                  <option value={evolution ? 'backward' : 'in'}>
                    {evolution ? '追溯前驱' : '入向'}
                  </option>
                  <option value={evolution ? 'forward' : 'out'}>
                    {evolution ? '追踪后继' : '出向'}
                  </option>
                </select>
                <ChevronDown aria-hidden />
              </span>
            </label>
            <label>
              深度
              <span className="a-select">
                <select value={depth} onChange={(event) => filter('depth', event.target.value)}>
                  {Array.from({ length: evolution ? 10 : 3 }, (_, i) => (
                    <option key={i + 1}>{i + 1}</option>
                  ))}
                </select>
                <ChevronDown aria-hidden />
              </span>
            </label>
            {!evolution && (
              <label>
                关系类型
                <span className="a-select">
                  <select
                    value={category}
                    onChange={(event) => filter('category', event.target.value)}
                  >
                    <option value="">全部关系</option>
                    {Object.entries(categories).map(([value, label]) => (
                      <option key={value} value={value}>
                        {label}
                      </option>
                    ))}
                  </select>
                  <ChevronDown aria-hidden />
                </span>
              </label>
            )}
          </div>
          <GraphResults
            key={query.toString()}
            query={query.toString()}
            read={read}
            channelName={channelName}
          />
        </>
      )}
    </>
  );
}

function GraphResults({
  query,
  read,
  channelName,
}: {
  query: string;
  read: MemoryReader;
  channelName?: string;
}) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{ graph?: Graph; error?: string }>({});
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    Promise.resolve()
      .then(() => {
        signal.throwIfAborted();
        return read(new URLSearchParams(query), signal);
      })
      .then((data) => {
        const graph = data as Graph | null;
        if (!graph || !Array.isArray(graph.nodes) || !Array.isArray(graph.edges))
          throw new Error('关系图谱返回的数据格式不正确。');
        if (!signal.aborted) setResult({ graph });
      })
      .catch((error) => {
        if (!signal.aborted)
          setResult({
            error:
              error instanceof Error && !(error instanceof TypeError)
                ? error.message
                : '暂时无法读取关系图谱。',
          });
      });
    return () => controller.abort();
  }, [query, read, attempt]);
  if (result.error)
    return (
      <div className="a-note">
        <p role="alert">{result.error}</p>
        <button
          className="a-secondary"
          onClick={() => {
            setResult({});
            setAttempt((value) => value + 1);
          }}
        >
          重新读取图谱
        </button>
      </div>
    );
  const graph = result.graph;
  if (!graph)
    return (
      <div className="a-inline-loading" role="status">
        <Loader2 size={18} className="spinning" aria-hidden="true" />
        <span>正在读取关系图谱…</span>
      </div>
    );
  const evolution = new URLSearchParams(query).get('section') === 'evolution';
  return <GraphCanvas graph={graph} evolution={evolution} channelName={channelName} />;
}

function shortLabel(text: string, max: number) {
  const chars = Array.from(text);
  return chars.length > max ? `${chars.slice(0, max - 1).join('')}…` : text;
}

function GraphCanvas({
  graph,
  evolution,
  channelName,
}: {
  graph: Graph;
  evolution: boolean;
  channelName?: string;
}) {
  function nodeLabel(node: Node) {
    if (node.kind === 'channel') return topicName(node.label || channelName || '当前主题');
    return node.label || '中心记忆';
  }
  const [selected, setSelected] = useState<string>(graph.anchor);
  const [scale, setScale] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const dragRef = useRef<{ x: number; y: number; panX: number; panY: number } | null>(null);

  const nodesByKey = useMemo(
    () => new Map(graph.nodes.map((node) => [`${node.kind}:${node.id}`, node])),
    [graph.nodes],
  );

  const layout = useMemo(() => {
    const positions = new Map<string, { x: number; y: number }>();
    if (evolution) {
      const byDepth = new Map<number, Node[]>();
      for (const node of graph.nodes) {
        const key = `${node.kind}:${node.id}`;
        const d = key === graph.anchor ? 0 : node.depth;
        const bucket = byDepth.get(d) ?? [];
        bucket.push(node);
        byDepth.set(d, bucket);
      }
      const colGap = 210;
      const rowGap = 86;
      for (const [depth, list] of byDepth.entries()) {
        const startY = -((list.length - 1) * rowGap) / 2;
        list.forEach((node, idx) => {
          positions.set(`${node.kind}:${node.id}`, {
            x: depth * colGap,
            y: startY + idx * rowGap,
          });
        });
      }
    } else {
      const rings = new Map<number, Node[]>();
      for (const node of graph.nodes) {
        const key = `${node.kind}:${node.id}`;
        if (key === graph.anchor) {
          positions.set(key, { x: 0, y: 0 });
          continue;
        }
        const r = Math.max(1, Math.abs(node.depth));
        const bucket = rings.get(r) ?? [];
        bucket.push(node);
        rings.set(r, bucket);
      }
      for (const [ring, list] of rings.entries()) {
        const count = list.length;
        const baseRadius = ring * 185 + Math.max(0, count - 6) * 18;
        const offset = (ring - 1) * 0.45;
        list.forEach((node, idx) => {
          const angle = offset + (idx / count) * Math.PI * 2 - Math.PI / 2;
          const rx = baseRadius * 1.18;
          const ry = baseRadius * 0.9;
          positions.set(`${node.kind}:${node.id}`, {
            x: Math.cos(angle) * rx,
            y: Math.sin(angle) * ry,
          });
        });
      }
    }
    return positions;
  }, [graph, evolution]);

  const activeEdges = useMemo(() => {
    if (!selected) return new Set<string>();
    const set = new Set<string>();
    for (const edge of graph.edges) {
      if (edge.from === selected || edge.to === selected) set.add(edge.id);
    }
    return set;
  }, [graph.edges, selected]);

  const connectedNodes = useMemo(() => {
    const set = new Set<string>();
    if (selected) set.add(selected);
    for (const edge of graph.edges) {
      if (edge.from === selected) set.add(edge.to);
      if (edge.to === selected) set.add(edge.from);
    }
    return set;
  }, [graph.edges, selected]);

  const bounds = useMemo(() => {
    let minX = -220;
    let maxX = 220;
    let minY = -160;
    let maxY = 160;
    for (const pos of layout.values()) {
      minX = Math.min(minX, pos.x - 110);
      maxX = Math.max(maxX, pos.x + 110);
      minY = Math.min(minY, pos.y - 60);
      maxY = Math.max(maxY, pos.y + 60);
    }
    return { x: minX, y: minY, w: maxX - minX, h: maxY - minY };
  }, [layout]);

  const presentCategories = useMemo(() => {
    const set = new Set<keyof typeof categories>();
    for (const edge of graph.edges) set.add(edge.category);
    return [...set];
  }, [graph.edges]);

  const selectedNode = nodesByKey.get(selected) ?? nodesByKey.get(graph.anchor);
  const selectedEdges = graph.edges.filter(
    (edge) =>
      selectedNode &&
      (edge.from === `${selectedNode.kind}:${selectedNode.id}` ||
        edge.to === `${selectedNode.kind}:${selectedNode.id}`),
  );

  function resetView() {
    setScale(1);
    setPan({ x: 0, y: 0 });
  }

  function onPointerDown(event: ReactPointerEvent<SVGSVGElement>) {
    if (event.button !== 0) return;
    if ((event.target as Element).closest('[data-graph-node]')) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    dragRef.current = { x: event.clientX, y: event.clientY, panX: pan.x, panY: pan.y };
  }

  function onPointerMove(event: ReactPointerEvent<SVGSVGElement>) {
    if (!dragRef.current) return;
    setPan({
      x: dragRef.current.panX + (event.clientX - dragRef.current.x),
      y: dragRef.current.panY + (event.clientY - dragRef.current.y),
    });
  }

  function onPointerUp() {
    dragRef.current = null;
  }

  function onWheel(event: ReactWheelEvent<SVGSVGElement>) {
    event.preventDefault();
    const factor = event.deltaY < 0 ? 1.1 : 0.91;
    setScale((prev) => Math.min(2.6, Math.max(0.45, Number((prev * factor).toFixed(2)))));
  }

  return (
    <>
      {graph.truncated && (
        <p className="a-status-note" role="status">
          结果已截断，可缩小深度或筛选关系类型。
        </p>
      )}
      <div className="a-graph-stage" aria-label="关系图谱画布">
        <div className="a-graph-toolbar">
          <span className="a-graph-stats">
            {graph.nodes.length} 个节点 · {graph.edges.length} 条关系
          </span>
          <div className="a-graph-zoom" role="group" aria-label="画布缩放">
            <button
              type="button"
              title="缩小"
              aria-label="缩小"
              onClick={() => setScale((s) => Math.max(0.45, Number((s - 0.15).toFixed(2))))}
            >
              <Minus size={14} />
            </button>
            <span>{Math.round(scale * 100)}%</span>
            <button
              type="button"
              title="放大"
              aria-label="放大"
              onClick={() => setScale((s) => Math.min(2.6, Number((s + 0.15).toFixed(2))))}
            >
              <Plus size={14} />
            </button>
            <button type="button" title="重置视图" aria-label="重置视图" onClick={resetView}>
              <RotateCcw size={14} />
            </button>
          </div>
        </div>
        <svg
          className="a-graph-svg"
          viewBox={`${bounds.x} ${bounds.y} ${bounds.w} ${bounds.h}`}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerLeave={onPointerUp}
          onWheel={onWheel}
        >
          <defs>
            {(Object.keys(categories) as (keyof typeof categories)[]).map((cat) => (
              <marker
                key={cat}
                id={`arrow-${cat}`}
                viewBox="0 0 10 10"
                refX="9"
                refY="5"
                markerWidth="6"
                markerHeight="6"
                orient="auto-start-reverse"
              >
                <path d="M 0 1.5 L 9 5 L 0 8.5 z" fill={categoryColors[cat]} />
              </marker>
            ))}
          </defs>
          <g transform={`translate(${pan.x} ${pan.y}) scale(${scale})`}>
            {graph.edges.map((edge, idx) => {
              const from = layout.get(edge.from);
              const to = layout.get(edge.to);
              if (!from || !to) return null;
              const dx = to.x - from.x;
              const dy = to.y - from.y;
              const dist = Math.hypot(dx, dy) || 1;
              const padEnd = edge.to === graph.anchor ? 52 : 46;
              const padStart = edge.from === graph.anchor ? 46 : 40;
              const ux = dx / dist;
              const uy = dy / dist;
              const sx = from.x + ux * Math.min(padStart, dist * 0.35);
              const sy = from.y + uy * Math.min(padStart, dist * 0.35);
              const ex = to.x - ux * Math.min(padEnd, dist * 0.35);
              const ey = to.y - uy * Math.min(padEnd, dist * 0.35);
              const curve = (idx % 2 === 0 ? 1 : -1) * Math.min(26, dist * 0.12);
              const cx = (sx + ex) / 2 - uy * curve;
              const cy = (sy + ey) / 2 + ux * curve;
              const active = activeEdges.has(edge.id);
              const dimmed = activeEdges.size > 0 && !active;
              const color = categoryColors[edge.category];
              return (
                <g
                  key={edge.id}
                  className={`a-graph-edge ${active ? 'is-active' : ''} ${dimmed ? 'is-dimmed' : ''}`}
                >
                  <path
                    d={`M ${sx} ${sy} Q ${cx} ${cy} ${ex} ${ey}`}
                    stroke={color}
                    strokeWidth={active ? 2.4 : 1.5}
                    fill="none"
                    markerEnd={`url(#arrow-${edge.category})`}
                  />
                  {active && presentCategories.length > 1 && (
                    <text x={cx} y={cy - 6} textAnchor="middle" className="a-graph-edge-label">
                      {categories[edge.category]}
                    </text>
                  )}
                </g>
              );
            })}
            {graph.nodes.map((node) => {
              const key = `${node.kind}:${node.id}`;
              const pos = layout.get(key);
              if (!pos) return null;
              const isRoot = key === graph.anchor;
              const isSelected = key === selected;
              const dimmed = connectedNodes.size > 0 && !connectedNodes.has(key);
              const text = shortLabel(nodeLabel(node), isRoot ? 10 : 8);
              const w = isRoot ? 148 : 124;
              const h = isRoot ? 54 : 44;
              return (
                <g
                  key={key}
                  data-graph-node
                  transform={`translate(${pos.x} ${pos.y})`}
                  className={`a-graph-node ${isRoot ? 'is-root' : ''} ${isSelected ? 'is-selected' : ''} ${node.kind === 'channel' ? 'is-channel' : ''} ${node.status === 'archived' ? 'is-archived' : ''} ${dimmed ? 'is-dimmed' : ''}`}
                  onClick={() => setSelected(key)}
                  onDoubleClick={() => {
                    if (!isRoot) navigate(graphLink(node.id, node.kind, node.status, evolution));
                  }}
                >
                  <title>{nodeLabel(node)}</title>
                  <rect x={-w / 2} y={-h / 2} width={w} height={h} rx={isRoot ? 16 : 12} />
                  <text textAnchor="middle" dy={isRoot ? 2 : 1} className="a-graph-node-title">
                    {text}
                  </text>
                  <text textAnchor="middle" dy={isRoot ? 17 : 15} className="a-graph-node-sub">
                    {isRoot
                      ? '中心'
                      : node.kind === 'channel'
                        ? '主题'
                        : node.status === 'archived'
                          ? '已归档'
                          : `${node.depth < 0 ? '前驱 ' : ''}${Math.abs(node.depth)} 跳`}
                  </text>
                </g>
              );
            })}
          </g>
        </svg>
        {presentCategories.length > 0 && (
          <div className="a-graph-legend" aria-label="关系图例">
            {presentCategories.map((cat) => (
              <span key={cat} className="a-graph-legend-item">
                <i style={{ background: categoryColors[cat] }} />
                {categories[cat]}
              </span>
            ))}
            <span className="a-graph-legend-tip">拖拽平移 · 滚轮缩放 · 双击节点设为中心</span>
          </div>
        )}
      </div>
      {selectedNode && (
        <section className="a-graph-inspector" aria-label="选中节点详情">
          <div className="a-graph-inspector-head">
            <div>
              <strong>{nodeLabel(selectedNode)}</strong>
              <div className="a-detail-pills">
                <span
                  className={`a-pill ${`${selectedNode.kind}:${selectedNode.id}` === graph.anchor ? 'a-pill-info' : 'a-pill-muted'}`}
                >
                  {`${selectedNode.kind}:${selectedNode.id}` === graph.anchor
                    ? '当前中心'
                    : `${selectedNode.depth < 0 ? '前驱 ' : ''}${Math.abs(selectedNode.depth)} 跳`}
                </span>
                <span className="a-pill a-pill-muted">
                  {selectedNode.kind === 'channel'
                    ? '主题'
                    : selectedNode.status === 'archived'
                      ? '已归档记忆'
                      : '记忆'}
                </span>
              </div>
            </div>
            <div className="a-row-actions">
              {`${selectedNode.kind}:${selectedNode.id}` !== graph.anchor && (
                <WorkspaceLink
                  className="a-secondary"
                  href={graphLink(
                    selectedNode.id,
                    selectedNode.kind,
                    selectedNode.status,
                    evolution,
                  )}
                >
                  <Focus size={14} aria-hidden />
                  设为中心
                </WorkspaceLink>
              )}
              {selectedNode.kind === 'channel' && `channel:${selectedNode.id}` !== graph.anchor && (
                <WorkspaceLink className="a-secondary" href={topicLink(selectedNode.id)}>
                  打开主题
                </WorkspaceLink>
              )}
              {selectedNode.kind === 'memory' && (
                <WorkspaceLink
                  className="a-secondary"
                  href={`${memories}?${new URLSearchParams({ id: selectedNode.id, status: selectedNode.status === 'archived' ? 'archived' : 'active' })}`}
                >
                  打开记忆
                  <ChevronRight size={14} aria-hidden />
                </WorkspaceLink>
              )}
            </div>
          </div>
          {selectedEdges.length > 0 && (
            <ul className="a-attr-list">
              {selectedEdges.map((edge) => (
                <li className="a-attr-row" key={edge.id}>
                  <span className="a-attr-copy">
                    <strong>{nodeLabel(nodesByKey.get(edge.from)!)}</strong>
                    <span className="a-edge-arrow" aria-hidden>
                      →
                    </span>
                    <strong>{nodeLabel(nodesByKey.get(edge.to)!)}</strong>
                    {edge.description && <small className="a-edge-desc">{edge.description}</small>}
                  </span>
                  <span className="a-pill a-pill-muted">{categories[edge.category]}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
      {!graph.edges.length && <p className="a-note">当前筛选下没有可见关系。</p>}
      {(graph.nodes.length > 1 || graph.edges.length > 0) && (
        <details className="a-graph-list-fallback">
          <summary>以列表查看全部节点与关系</summary>
          <ul className="a-attr-list">
            {graph.edges.map((edge) => (
              <li className="a-attr-row" key={edge.id}>
                <span className="a-attr-copy">
                  <strong>{nodeLabel(nodesByKey.get(edge.from)!)}</strong>
                  <span className="a-edge-arrow" aria-hidden>
                    →
                  </span>
                  <strong>{nodeLabel(nodesByKey.get(edge.to)!)}</strong>
                  {edge.description && <small className="a-edge-desc">{edge.description}</small>}
                </span>
                <span className="a-pill a-pill-muted">{categories[edge.category]}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  );
}
