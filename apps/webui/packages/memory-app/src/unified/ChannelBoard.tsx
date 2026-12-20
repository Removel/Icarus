import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { forceCollide, forceLink, forceManyBody, forceSimulation, forceX, forceY } from 'd3-force';
import {
  BookOpen,
  Box,
  CalendarDays,
  List,
  Maximize,
  Minus,
  Plus,
  RefreshCw,
  ScrollText,
  Search,
  Tag,
  UserRound,
} from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import type { Row } from './ServiceMemories';
import './channel-board.css';

const symbols = {
  knowledge: {
    name: '知识',
    icon: BookOpen,
    color: 'blue',
    path: 'M-15-26 H7 L21-12 V20 Q21 26 15 26 H-15 Q-21 26-21 20 V-20 Q-21-26-15-26 Z M7-26 V-12 H21',
  },
  person: {
    name: '人物',
    icon: UserRound,
    color: 'teal',
    path: 'M-25 0 A25 25 0 1 0 25 0 A25 25 0 1 0-25 0 Z',
  },
  event: {
    name: '事件',
    icon: CalendarDays,
    color: 'orange',
    path: 'M-4-25 Q0-32 4-25 L29 18 Q32 24 25 24 H-25 Q-32 24-29 18 Z',
  },
  rule: {
    name: '规则',
    icon: ScrollText,
    color: 'blue',
    path: 'M0-27 24-14 24 14 0 27-24 14-24-14 Z',
  },
  thing: {
    name: '事物',
    icon: Box,
    color: 'teal',
    path: 'M-14-23 H14 Q23-23 23-14 V14 Q23 23 14 23 H-14 Q-23 23-23 14 V-14 Q-23-23-14-23 Z',
  },
  attribute: { name: '属性', icon: Tag, color: 'orange', path: 'M0-29 29 0 0 29-29 0 Z' },
};

type Kind = keyof typeof symbols;
export function nodeKind(row: Row): Kind {
  if (row.kind !== 'entity') return row.kind;
  if (row.attribute) return 'attribute';
  return row.text.trim().toLowerCase() === 'person' ? 'person' : 'thing';
}
export const nodeLabel = (row: Row) => symbols[nodeKind(row)].name;

export type BoardEdge = {
  id: string;
  from: string;
  to: string;
  category: 'identity' | 'evolution' | 'related' | 'attribute' | 'membership';
  description: string;
};
type Props = {
  title: string;
  listHref: string;
  items: Row[];
  edges: BoardEdge[];
  selectedId: string | null;
  onSelect: (id: string) => void;
  refresh: () => void;
  refreshing: boolean;
};

function Glyph({ kind }: { kind: Kind }) {
  const { icon: Icon, color, path } = symbols[kind];
  return (
    <g className={`board-symbol is-${color}`} aria-hidden="true">
      <path d={path} className="board-shape" />
      <Icon
        x={-11}
        y={kind === 'event' ? -5 : kind === 'knowledge' ? -8 : -11}
        style={{ width: 22, height: 22 }}
      />
    </g>
  );
}

// D3 mutates simulation objects. Keep the page (also used by the drawer) immutable.
function layout(items: Row[], edges: BoardEdge[]) {
  const nodes = items.map((row, i) => {
    const angle = i * 2.39996;
    const title = (row.title || row.text).trim().replace(/\s+/g, ' ');
    return {
      row,
      kind: nodeKind(row),
      title,
      label: Array.from(title.slice(0, 20)),
      search: [title, row.text, row.context, ...(row.tags ?? [])].join(' ').toLowerCase(),
      x: Math.cos(angle) * Math.sqrt(i) * 80,
      y: Math.sin(angle) * Math.sqrt(i) * 80,
      neighbors: new Set<string>(),
    };
  });
  const byId = new Map(nodes.map((node) => [node.row.id, node]));
  const links = edges.map((edge) => {
    const source = byId.get(edge.from)!;
    const target = byId.get(edge.to)!;
    source.neighbors.add(edge.to);
    target.neighbors.add(edge.from);
    return { source, target, edge };
  });
  if (nodes.length > 1) {
    forceSimulation(nodes)
      .force('link', forceLink(links).distance(155))
      .force('charge', forceManyBody().strength(-1200).distanceMax(600))
      .force('x', forceX().strength(0.042))
      .force('y', forceY().strength(0.09))
      .force('collision', forceCollide(69).iterations(2))
      .stop()
      .alphaDecay(0.07)
      .tick(80);
  }
  const xs = nodes.map((n) => n.x);
  const ys = nodes.map((n) => n.y);
  const left = Math.min(0, ...xs),
    right = Math.max(0, ...xs);
  const top = Math.min(0, ...ys),
    bottom = Math.max(0, ...ys);
  for (const node of nodes) {
    node.x -= (left + right) / 2;
    node.y -= (top + bottom) / 2;
  }
  return { nodes, byId, links, width: right - left + 172, height: bottom - top + 164 };
}

const initial = { x: 0, y: 0, zoom: 1 };
function scaled(view: typeof initial, factor: number, x = 0, y = 0) {
  const zoom = Math.max(0.3, Math.min(16, view.zoom * factor));
  const ratio = zoom / view.zoom;
  return { x: x + (view.x - x) * ratio, y: y + (view.y - y) * ratio, zoom };
}

export default function ChannelBoard({
  title,
  listHref,
  items,
  edges,
  selectedId,
  onSelect,
  refresh,
  refreshing,
}: Props) {
  const graph = useMemo(() => layout(items, edges), [items, edges]);
  const stage = useRef<HTMLDivElement>(null);
  const drag = useRef<{ x: number; y: number } | null>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [view, setView] = useState(initial);
  const [preview, setPreview] = useState<string>();
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<Kind>();
  const term = query.trim().toLowerCase();
  const matches = useMemo(() => {
    if (!term && !filter) return null;
    return new Set(
      graph.nodes
        .filter((n) => (!filter || n.kind === filter) && n.search.includes(term))
        .map((n) => n.row.id),
    );
  }, [graph, term, filter]);

  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => setSize(entry.contentRect));
    observer.observe(stage.current!);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    const element = stage.current!;
    function wheel(event: WheelEvent) {
      event.preventDefault();
      const rect = element.getBoundingClientRect();
      const x = event.clientX - rect.left - rect.width / 2;
      const y = event.clientY - rect.top - rect.height / 2;
      setView((v) => scaled(v, event.deltaY < 0 ? 1.14 : 1 / 1.14, x, y));
    }
    element.addEventListener('wheel', wheel, { passive: false });
    return () => element.removeEventListener('wheel', wheel);
  }, []);

  const scale = view.zoom * Math.min(1.24, size.width / graph.width, size.height / graph.height);
  const cx = size.width / 2 + view.x;
  const cy = size.height / 2 + view.y;
  const glyphScale = Math.min(1.55, Math.max(0.22, scale));
  const labelLength = Math.max(4, Math.min(9, Math.floor(scale * 9)));
  const active = graph.byId.get(selectedId ?? preview ?? '');
  const tip = !selectedId && active;
  return (
    <section className="channel-board" aria-label="主题图谱">
      <header className="board-header">
        <div className="board-heading">
          <h1 title={title}>{title}</h1>
          <small role="status">
            {matches
              ? `匹配 ${matches.size} / ${items.length} 个节点`
              : `${items.length} 个节点 · ${edges.length} 条关系`}
          </small>
        </div>
        <label className="board-search">
          <Search aria-hidden />
          <input
            type="search"
            aria-label="查找节点"
            placeholder="查找节点"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </label>
        <button
          type="button"
          title="刷新"
          aria-label="刷新"
          onClick={refresh}
          disabled={refreshing}
        >
          <RefreshCw aria-hidden className={refreshing ? 'spinning' : undefined} />
        </button>
        <WorkspaceLink href={listHref}>
          <List aria-hidden />
          列表
        </WorkspaceLink>
      </header>
      <div className="board-stage" ref={stage}>
        {!items.length ? (
          <p className="board-empty">这个主题还没有活跃记忆。</p>
        ) : (
          <svg
            className="board-map"
            aria-label="记忆关系网络"
            onPointerDown={(e) => {
              if (e.button !== 0 || (e.target as Element).closest('[data-graph-node]')) return;
              e.currentTarget.setPointerCapture(e.pointerId);
              drag.current = { x: e.clientX - view.x, y: e.clientY - view.y };
              setPreview(undefined);
            }}
            onPointerMove={(e) => {
              if (!drag.current) return;
              setView({ ...view, x: e.clientX - drag.current.x, y: e.clientY - drag.current.y });
            }}
            onLostPointerCapture={() => {
              drag.current = null;
            }}
          >
            <g transform={`translate(${cx} ${cy})`}>
              {graph.links.map(({ source, target, edge }) => {
                const highlight = active === source || active === target;
                const x = source.x * scale,
                  y = source.y * scale;
                const dx = (target.x - source.x) * scale,
                  dy = (target.y - source.y) * scale;
                const end = Math.hypot(dx, dy) - 30 * glyphScale;
                return (
                  <g
                    key={edge.id}
                    className={`board-link ${highlight ? 'is-active' : active || matches ? 'is-dimmed' : ''}`}
                    transform={`translate(${x} ${y}) rotate(${(Math.atan2(dy, dx) * 180) / Math.PI})`}
                  >
                    <line x2={end} />
                    {highlight && <path d={`M${end - 6} -4 L${end} 0 l-6 4`} />}
                  </g>
                );
              })}
              {graph.nodes.map((node) => {
                const id = node.row.id;
                const focused = active === node;
                const highlighted = active ? focused || active.neighbors.has(id) : matches?.has(id);
                const dim = highlighted === false;
                return (
                  <g
                    key={id}
                    data-graph-node=""
                    role="button"
                    tabIndex={0}
                    aria-label={`${symbols[node.kind].name}：${node.title}`}
                    transform={`translate(${node.x * scale} ${node.y * scale})`}
                    className={`board-node ${focused ? 'is-active' : dim ? 'is-dimmed' : highlighted ? 'is-highlighted' : ''}`}
                    onPointerEnter={(e) => {
                      if (!drag.current && e.pointerType !== 'touch') setPreview(id);
                    }}
                    onPointerLeave={() => setPreview(undefined)}
                    onFocus={() => setPreview(id)}
                    onBlur={() => setPreview(undefined)}
                    onClick={() => onSelect(id)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        onSelect(id);
                      }
                      if (e.key === 'Escape') setPreview(undefined);
                    }}
                  >
                    <circle r={Math.max(12, 32 * glyphScale)} fill="transparent" />
                    <g transform={`scale(${glyphScale})`}>
                      <Glyph kind={node.kind} />
                    </g>
                    {scale >= 0.45 && (
                      <text textAnchor="middle" y={29 * glyphScale + 17}>
                        {node.label.length > labelLength
                          ? node.label.slice(0, labelLength - 1).join('') + '…'
                          : node.title}
                      </text>
                    )}
                  </g>
                );
              })}
            </g>
          </svg>
        )}
        {tip && (
          <div
            className="board-preview"
            role="tooltip"
            style={{
              left: Math.max(8, Math.min(size.width - 274, cx + tip.x * scale - 133)),
              top:
                cy + tip.y * scale + (tip.y * scale + view.y > 0 ? -1 : 1) * (30 * glyphScale + 8),
              transform: tip.y * scale + view.y > 0 ? 'translateY(-100%)' : undefined,
            }}
          >
            <small>
              {symbols[tip.kind].name} · {tip.neighbors.size} 个关联节点
            </small>
            <strong>{tip.title}</strong>
            {tip.row.title && tip.kind !== 'person' && <p>{tip.row.text}</p>}
            {tip.row.context && <p>{tip.row.context}</p>}
          </div>
        )}
      </div>
      <footer className="board-footer">
        <div className="board-legend" role="group" aria-label="按类型高亮">
          {(Object.keys(symbols) as Kind[]).map((kind) => (
            <button
              key={kind}
              aria-pressed={filter === kind}
              onClick={() => setFilter(filter === kind ? undefined : kind)}
            >
              <svg aria-hidden viewBox="-32 -32 64 64">
                <Glyph kind={kind} />
              </svg>
              {symbols[kind].name}
            </button>
          ))}
        </div>
        <div className="board-zoom" role="group" aria-label="画布缩放">
          <button aria-label="缩小" onClick={() => setView((v) => scaled(v, 0.8))}>
            <Minus aria-hidden />
          </button>
          <span>{Math.round(view.zoom * 100)}%</span>
          <button aria-label="放大" onClick={() => setView((v) => scaled(v, 1.25))}>
            <Plus aria-hidden />
          </button>
          <button aria-label="重置视图" title="适应画布" onClick={() => setView(initial)}>
            <Maximize aria-hidden />
          </button>
        </div>
      </footer>
    </section>
  );
}
