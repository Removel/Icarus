import { memo } from 'react';
import { BrandMark } from '@icarus/ui';
import ChatContent from './ChatContent';
import ChatMessageActions from './ChatMessageActions';
import type { ChatItem } from './updates';
import type { WebSource } from './webSearch';
import ChatImages from './ChatImages';
import type { ImageResource } from './imageResources';

export default memo(function ChatMessage({
  item,
  progress,
  active,
  loading,
  disabled,
  prompt,
  sources,
  onGrowth,
  onCompose,
  anchor,
  workspace,
  sessionId,
}: {
  item: ChatItem;
  progress: boolean;
  active: boolean;
  loading: boolean;
  disabled: boolean;
  prompt?: ChatItem;
  sources?: WebSource[];
  onGrowth: () => void;
  onCompose: (text: string, resources?: ImageResource[]) => void;
  anchor: (id: string, node: HTMLElement | null) => void;
  workspace: string;
  sessionId: string;
}) {
  const live = Boolean(item.kind === 'assistant' && item.live && active && !loading);
  return (
    <article
      ref={(node) => anchor(item.id, node)}
      tabIndex={-1}
      className={
        progress
          ? 'chat-progress-text'
          : `msg ${item.kind === 'user' ? 'msg-user' : 'msg-ai'} chat-message chat-${item.kind}`
      }
      aria-label={progress ? '执行说明' : undefined}
      data-live={(item.kind === 'assistant' && item.live) || undefined}
    >
      {progress ? null : item.kind === 'assistant' ? (
        <strong className="chat-author">
          <BrandMark size={20} />
          Icarus
        </strong>
      ) : (
        <strong className="dsw-sr-only">{item.kind === 'user' ? '你' : '执行失败'}</strong>
      )}
      {item.kind === 'user' ? (
        <>
          {item.resources?.length ? (
            <ChatImages
              resources={item.resources}
              workspace={workspace}
              session={sessionId}
              onGrowth={onGrowth}
            />
          ) : null}
          {item.text && <div className="bubble">{item.text}</div>}
        </>
      ) : (
        <div className={item.kind === 'error' ? 'error-card' : 'body'}>
          {/* Keep ChatContent mounted as a streaming preamble becomes the final answer. */}
          <ChatContent
            text={item.text}
            live={live && !progress}
            streaming={live && !item.final}
            onGrowth={onGrowth}
            sources={sources}
          />
        </div>
      )}
      {item.label && <small className="chat-message-state">{item.label}</small>}
      {!progress &&
        (item.kind === 'user' || (item.kind === 'assistant' && item.final)) &&
        (item.text || item.resources?.length) && (
          <ChatMessageActions
            text={item.text}
            user={item.kind === 'user'}
            onCompose={onCompose}
            disabled={disabled}
            prompt={prompt}
            resources={item.resources}
          />
        )}
    </article>
  );
});
