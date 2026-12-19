import ChatContent from './ChatContent';
import ThinkingWave from './ThinkingWave';
import { IconThinking, IconChevronDown } from './dswui/Icons';
import useChatText from './useChatText';
import type { ChatItem } from './updates';

export default function ChatReasoning({
  expanded,
  onDisclosure,
  entry,
  running,
  active,
  loading,
  onGrowth,
}: {
  expanded?: boolean;
  onDisclosure: (expanded: boolean) => void;
  entry: ChatItem;
  running: boolean;
  active: boolean;
  loading: boolean;
  onGrowth: () => void;
}) {
  const thinking = running && !entry.final;
  const open = expanded ?? Boolean(thinking && entry.live && !loading);
  // Keep the reveal cursor when the user collapses and reopens a live step.
  const content = useChatText(entry.text, Boolean(entry.live && active && !loading), onGrowth);
  return (
    <details className="chat-message chat-thinking" open={open}>
      <summary
        className="think-head"
        onClick={(event) => {
          event.preventDefault();
          onDisclosure(!open);
        }}
      >
        <IconThinking className="think-icon" />
        <span>{thinking ? '正在思考' : '已思考'}</span>
        {thinking && <ThinkingWave active={active && !loading} />}
        <span className="caret" aria-hidden="true">
          <IconChevronDown />
        </span>
      </summary>
      <div
        className="think-body chat-reasoning-text"
        data-streaming={content !== entry.text || undefined}
      >
        <ChatContent
          text={content}
          live={false}
          streaming={Boolean(entry.live && (!entry.final || content !== entry.text))}
          onGrowth={onGrowth}
        />
      </div>
    </details>
  );
}
