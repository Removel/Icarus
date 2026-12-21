import { useEffect, useState } from 'react';
import {
  IconEdit,
  IconLike,
  IconDislike,
  IconRefresh,
  IconSpeaker,
  IconShare,
} from './dswui/Icons';
import ChatCopyButton from './ChatCopyButton';
import type { ImageResource } from './imageResources';
import type { ChatItem } from './updates';

export default function ChatMessageActions({
  text,
  user,
  onCompose,
  prompt,
  disabled,
  resources,
}: {
  text: string;
  user: boolean;
  onCompose: (text: string, resources?: ImageResource[]) => void;
  resources?: ImageResource[];
  prompt?: ChatItem;
  disabled: boolean;
}) {
  const [feedback, setFeedback] = useState<'like' | 'dislike' | null>(null);
  const [speaking, setSpeaking] = useState(false);
  const [notice, setNotice] = useState('');
  useEffect(
    () => () => {
      if ('speechSynthesis' in window) window.speechSynthesis.cancel();
    },
    [],
  );
  useEffect(() => {
    if (!notice) return;
    const timer = setTimeout(() => setNotice(''), 2500);
    return () => clearTimeout(timer);
  }, [notice]);
  return (
    <div className={`msg-actions ${user ? '' : 'assistant-actions'} chat-message-actions`}>
      {text && <ChatCopyButton text={text} label={user ? '复制消息' : '复制回答'} />}
      {user ? (
        <button
          className="icon-btn"
          title="编辑为新消息"
          aria-label="编辑为新消息"
          disabled={disabled}
          onClick={() => onCompose(text, resources)}
        >
          <IconEdit />
        </button>
      ) : (
        <>
          <button
            className="icon-btn"
            title="再次提问（填入输入框）"
            aria-label="再次提问"
            disabled={disabled || !(prompt?.text || prompt?.resources?.length)}
            onClick={() => {
              if (prompt) onCompose(prompt.text, prompt.resources);
            }}
          >
            <IconRefresh />
          </button>
          {(
            [
              { value: 'like', label: '有帮助', icon: IconLike },
              { value: 'dislike', label: '没帮助', icon: IconDislike },
            ] as const
          ).map((item) => (
            <button
              key={item.value}
              className={`icon-btn ${feedback === item.value ? 'active' : ''}`}
              title={item.label}
              aria-label={item.label}
              aria-pressed={feedback === item.value}
              onClick={() => {
                const selected = feedback !== item.value;
                setFeedback(selected ? item.value : null);
                setNotice(selected ? `本页已标记「${item.label}」` : '已取消标记');
              }}
            >
              <item.icon />
            </button>
          ))}
          <button
            className={`icon-btn ${speaking ? 'active' : ''}`}
            title={speaking ? '停止朗读' : '朗读'}
            aria-label={speaking ? '停止朗读' : '朗读'}
            onClick={() => {
              if (!('speechSynthesis' in window)) {
                setNotice('当前浏览器不支持朗读');
                return;
              }
              window.speechSynthesis.cancel();
              if (speaking) {
                setSpeaking(false);
                return;
              }
              const speech = new SpeechSynthesisUtterance(text);
              speech.lang = 'zh-CN';
              speech.onend = () => setSpeaking(false);
              speech.onerror = () => setSpeaking(false);
              setSpeaking(true);
              window.speechSynthesis.speak(speech);
            }}
          >
            <IconSpeaker />
          </button>
          <button
            className="icon-btn"
            title="分享回答"
            aria-label="分享回答"
            onClick={async () => {
              try {
                if (navigator.share) await navigator.share({ text });
                else {
                  await navigator.clipboard.writeText(text);
                  setNotice('回答已复制，可粘贴分享');
                }
              } catch (error) {
                if (!(error instanceof DOMException && error.name === 'AbortError'))
                  setNotice('分享失败，请复制回答');
              }
            }}
          >
            <IconShare />
          </button>
        </>
      )}
      {notice && (
        <span className="msg-meta chat-notice" role="status">
          {notice}
        </span>
      )}
    </div>
  );
}
