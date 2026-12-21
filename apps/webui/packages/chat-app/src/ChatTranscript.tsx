import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import ChatMessage from './ChatMessage';
import ChatReasoning from './ChatReasoning';
import ChatSearch from './ChatSearch';
import ChatTool from './ChatTool';
import { IconChevronDown, IconThinking } from './dswui/Icons';
import { ScrollNav } from './dswui/ScrollNav';
import type { Transcript, ChatItem } from './updates';
import type { WebSource } from './webSearch';
import type { ImageResource } from './imageResources';

type Row = {
  id: string;
  item: ChatItem;
  process: boolean;
  prompt?: ChatItem;
  sources?: WebSource[];
};

export default function ChatTranscript({
  transcript,
  active,
  sessionId,
  workspace,
  loading,
  submitting,
  onCompose,
}: {
  transcript: Transcript;
  active: boolean;
  sessionId: string;
  workspace: string;
  loading: boolean;
  submitting: boolean;
  onCompose: (text: string, resources?: ImageResource[]) => void;
}) {
  const scroll = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const followedTop = useRef(0);
  const previousHeight = useRef(0);
  const measuredRows = useRef(new Map<string, number>());
  const frame = useRef<number | undefined>(undefined);
  const anchors = useRef(new Map<string, HTMLElement>());
  const pendingJump = useRef<string | undefined>(undefined);
  const suppressGrowthUntil = useRef(0);
  const [away, setAway] = useState(false);
  const [position, setPosition] = useState<string | null>(null);
  const [disclosures, setDisclosures] = useState<Record<string, boolean>>({});
  const { rows, outline, waiting } = useMemo(() => {
    const rows: Row[] = [];
    const sources = new Map<string | undefined, WebSource[]>();
    const toolSteps = new Set<string>();
    const latestSteps = new Map<string | undefined, number>();
    for (const item of transcript.items) {
      if (item.search) sources.set(item.taskId, item.search.sources);
      if (item.step !== undefined) {
        latestSteps.set(item.taskId, Math.max(latestSteps.get(item.taskId) ?? 0, item.step));
        if (item.kind === 'tool') toolSteps.add(`${item.taskId}:${item.step}`);
      }
    }
    let prompt: ChatItem | undefined;
    let lastUser = -1;
    const responding = new Set<string | undefined>();
    transcript.items.forEach((item, index) => {
      if (item.kind === 'user') {
        prompt = item;
        lastUser = index;
      } else responding.add(item.taskId);
      // Text deltas have no tool-call decision yet. Keep them in the process
      // until the complete response confirms whether they are an answer.
      const progress =
        item.kind === 'assistant' &&
        ((!item.final && !transcript.finished.has(item.taskId ?? '')) ||
          item.hasToolCalls === true ||
          (item.step !== undefined && toolSteps.has(`${item.taskId}:${item.step}`)) ||
          (item.hasToolCalls === false &&
            item.step !== undefined &&
            item.step < (latestSteps.get(item.taskId) ?? 0)));
      // Keep the event's original position. A later tool completion or final
      // text replaces the same keyed row, even across a user correction.
      const process =
        progress || item.kind === 'thinking' || item.kind === 'tool' || item.kind === 'search';
      rows.push({ id: item.id, item, process, prompt, sources: sources.get(item.taskId) });
    });
    return {
      rows,
      outline: transcript.items
        .filter((item) => item.kind === 'user')
        .map((item) => ({ id: item.id, title: item.text || '图片消息' })),
      waiting:
        !loading &&
        (submitting
          ? !transcript.items.slice(lastUser + 1).some((item) => item.kind !== 'user')
          : transcript.tasks.some((task) => !responding.has(task))),
    };
  }, [transcript.items, transcript.tasks, transcript.finished, loading, submitting]);
  // Small conversations keep native full-document selection and browser find.
  const virtual = rows.length >= 80;
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroll.current,
    getItemKey: (index) => rows[index].id,
    estimateSize: (index) =>
      measuredRows.current.get(rows[index].id) ??
      (rows[index].process ? 40 : rows[index].item.kind === 'user' ? 100 : 200),
    overscan: 6,
    enabled: virtual && active,
    initialOffset: () => followedTop.current,
    scrollMargin: 8,
    useAnimationFrameWithResizeObserver: true,
  });
  const onGrowth = useCallback(() => {
    if (performance.now() < suppressGrowthUntil.current) return;
    if (frame.current !== undefined) return;
    frame.current = requestAnimationFrame(() => {
      frame.current = undefined;
      if (performance.now() < suppressGrowthUntil.current) return;
      const node = scroll.current;
      if (!follow.current || !node || !node.clientHeight) return;
      node.scrollTop = node.scrollHeight;
      followedTop.current = node.scrollTop;
    });
  }, []);
  const onUserDisclosure = useCallback((key: string, expanded: boolean) => {
    suppressGrowthUntil.current = performance.now() + 260;
    if (frame.current !== undefined) {
      cancelAnimationFrame(frame.current);
      frame.current = undefined;
    }
    setDisclosures((previous) =>
      previous[key] === expanded ? previous : { ...previous, [key]: expanded },
    );
  }, []);
  const anchor = useCallback((id: string, node: HTMLElement | null) => {
    if (node) anchors.current.set(id, node);
    else anchors.current.delete(id);
  }, []);
  useLayoutEffect(() => {
    follow.current = true;
    followedTop.current = 0;
    pendingJump.current = undefined;
    suppressGrowthUntil.current = 0;
    setAway(false);
    setPosition(null);
  }, [sessionId]);
  useLayoutEffect(() => {
    if (!active) return;
    // Paint cached history at the bottom immediately, before presentation frames.
    if (follow.current && scroll.current) {
      scroll.current.scrollTop = scroll.current.scrollHeight;
      followedTop.current = scroll.current.scrollTop;
    }
    onGrowth();
  }, [rows.length, sessionId, active, loading, onGrowth]);
  useLayoutEffect(() => {
    const node = content.current;
    if (!node || !active) return;
    const observer = new ResizeObserver(onGrowth);
    observer.observe(node);
    return () => observer.disconnect();
  }, [active, onGrowth]);
  useLayoutEffect(() => {
    if (virtual || !active || !content.current) return;
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const id = (entry.target as HTMLElement).dataset.rowId;
        if (id)
          measuredRows.current.set(
            id,
            entry.borderBoxSize[0]?.blockSize ?? entry.contentRect.height,
          );
      }
    });
    measuredRows.current.clear();
    for (const row of content.current.querySelectorAll('.chat-row')) observer.observe(row);
    return () => observer.disconnect();
  }, [virtual, active, rows.length, sessionId]);
  useLayoutEffect(
    () => () => {
      if (frame.current !== undefined) cancelAnimationFrame(frame.current);
      frame.current = undefined;
    },
    [],
  );
  const visible = virtualizer.getVirtualItems();
  useLayoutEffect(() => {
    const id = pendingJump.current;
    const target = id && anchors.current.get(id);
    const container = scroll.current;
    if (!target || !container) return;
    pendingJump.current = undefined;
    virtualizer.cancelScroll();
    container.scrollTop +=
      target.getBoundingClientRect().top - container.getBoundingClientRect().top - 20;
    target.focus({ preventScroll: true });
  });
  function jump(id: string) {
    const node = anchors.current.get(id);
    const container = scroll.current;
    if (!container) return;
    follow.current = false;
    setAway(true);
    setPosition(id);
    if (node) {
      container.scrollTop +=
        node.getBoundingClientRect().top - container.getBoundingClientRect().top - 20;
      node.focus({ preventScroll: true });
    } else {
      pendingJump.current = id;
      virtualizer.scrollToIndex(
        rows.findIndex((row) => row.id === id),
        { align: 'start' },
      );
    }
  }
  const disabled = submitting || loading || transcript.tasks.length > 0;
  function renderRow(row: Row) {
    const { item } = row;
    if (row.process) {
      const running = Boolean(item.taskId && transcript.tasks.includes(item.taskId));
      const disclosure = {
        expanded: disclosures[row.id],
        onDisclosure: (open: boolean) => onUserDisclosure(row.id, open),
      };
      if (item.kind === 'thinking')
        return (
          <ChatReasoning
            {...disclosure}
            entry={item}
            running={running}
            active={active}
            loading={loading}
            onGrowth={onGrowth}
          />
        );
      if (item.kind === 'tool') return <ChatTool {...disclosure} entry={item} />;
      if (item.kind === 'search' && item.search)
        return (
          <ChatSearch {...disclosure} search={item.search} active={active && running && !loading} />
        );
    }
    return (
      <ChatMessage
        item={row.item}
        progress={row.process}
        workspace={workspace}
        sessionId={sessionId}
        active={active}
        loading={loading}
        disabled={disabled}
        prompt={row.prompt}
        sources={row.sources}
        onCompose={onCompose}
        onGrowth={onGrowth}
        anchor={anchor}
      />
    );
  }
  return (
    <div className="chat-transcript-frame">
      <ScrollNav items={outline} active={position} onJump={jump} />
      <div
        ref={scroll}
        className="scroll-area chat-transcript"
        role="log"
        aria-label="对话记录"
        aria-live="polite"
        aria-busy={loading}
        onWheel={(event) => {
          if (event.deltaY < 0) {
            virtualizer.cancelScroll();
            follow.current = false;
            setAway(true);
          }
        }}
        onTouchStart={() => {
          virtualizer.cancelScroll();
          follow.current = false;
        }}
        onScroll={() => {
          const node = scroll.current!;
          if (!active || !node.clientHeight) return;
          const resized = previousHeight.current !== node.scrollHeight;
          const bottom = node.scrollHeight - node.scrollTop - node.clientHeight < 64;
          if (bottom) follow.current = true;
          else if (!resized && node.scrollTop < followedTop.current - 2) follow.current = false;
          previousHeight.current = node.scrollHeight;
          followedTop.current = node.scrollTop;
          setAway(!follow.current);
        }}
      >
        <div ref={content} className="chat-inner">
          {loading && !transcript.items.length && <div role="status">正在加载对话</div>}
          <div
            className={virtual ? 'chat-virtual-items' : undefined}
            data-virtualized={virtual || undefined}
            style={virtual ? { height: virtualizer.getTotalSize() } : undefined}
          >
            {virtual
              ? visible.map((item) => (
                  <div
                    key={item.key}
                    ref={virtualizer.measureElement}
                    data-index={item.index}
                    className="chat-virtual-row"
                    style={{ transform: `translateY(${item.start - 8}px)` }}
                  >
                    {renderRow(rows[item.index])}
                  </div>
                ))
              : rows.map((row) => (
                  <div className="chat-row" data-row-id={row.id} key={row.id}>
                    {renderRow(row)}
                  </div>
                ))}
          </div>
          {waiting && (
            <div className="think thinking chat-response-pending" role="status">
              <IconThinking className="think-icon" />
              <span className="think-label">正在思考中</span>
            </div>
          )}
          <div style={{ height: 8 }} />
        </div>
      </div>
      {away && (
        <button
          className="scroll-bottom chat-latest"
          title="回到底部"
          aria-label="回到最新消息"
          onClick={() => {
            virtualizer.cancelScroll();
            pendingJump.current = undefined;
            suppressGrowthUntil.current = 0;
            follow.current = true;
            setAway(false);
            onGrowth();
          }}
        >
          <IconChevronDown width={14} height={14} />
        </button>
      )}
    </div>
  );
}
