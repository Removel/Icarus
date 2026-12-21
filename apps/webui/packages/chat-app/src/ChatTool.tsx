import { Check, ChevronRight, CircleAlert, LoaderCircle, Square, Terminal } from 'lucide-react';
import type { ChatItem } from './updates';

export default function ChatTool({
  entry,
  expanded = false,
  onDisclosure,
}: {
  entry: ChatItem;
  expanded?: boolean;
  onDisclosure: (expanded: boolean) => void;
}) {
  const status = entry.toolStatus ?? (entry.final ? 'success' : 'running');
  const StatusIcon = { running: LoaderCircle, success: Check, error: CircleAlert, stopped: Square }[
    status
  ];
  return (
    <details className="chat-message chat-tool" data-status={status} open={expanded}>
      <summary
        onClick={(event) => {
          event.preventDefault();
          onDisclosure(!expanded);
        }}
      >
        <Terminal size={16} className="chat-tool-icon" aria-hidden="true" />
        <span className="chat-tool-name" title={entry.label}>
          {entry.label}
        </span>
        <span className="chat-tool-status">
          <StatusIcon size={14} aria-hidden="true" />
          {entry.text}
        </span>
        <ChevronRight className="chat-tool-caret" size={14} aria-hidden="true" />
      </summary>
      {expanded && (
        <div className="chat-tool-detail">
          {entry.arguments && (
            <section>
              <h4>输入参数</h4>
              <pre>{entry.arguments}</pre>
            </section>
          )}
          {entry.final && entry.detail && (
            <section>
              <h4>{status === 'error' ? '错误信息' : '执行结果'}</h4>
              <pre>{entry.detail}</pre>
            </section>
          )}
          {!entry.arguments && !entry.detail && <p>没有可显示的工具明细。</p>}
        </div>
      )}
    </details>
  );
}
