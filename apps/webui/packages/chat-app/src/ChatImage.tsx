import { useEffect, useState } from 'react';
import type { Gateway } from './gateway';

type AssetReply = { media_type: string; base64: string };

// 图片走 HTTP：内容是内容寻址的，浏览器和网关都能长期缓存，不必每次把
// base64 塞进 WebSocket 帧。RPC 仅作为旧网关/测试环境的回退路径。
function imageUrl(workspace: string, sessionId: string, asset: string) {
  return `/i/${encodeURIComponent(sessionId)}/${asset}?workspace=${encodeURIComponent(workspace)}`;
}

export default function ChatImage({
  asset,
  gateway,
  workspace,
  sessionId,
}: {
  asset: string;
  gateway?: Gateway;
  workspace: string;
  sessionId: string;
}) {
  const [src, setSrc] = useState('');
  const [failed, setFailed] = useState(false);
  const [usedFallback, setUsedFallback] = useState(false);

  useEffect(() => {
    setFailed(false);
    setUsedFallback(false);
    setSrc(workspace && sessionId ? imageUrl(workspace, sessionId, asset) : '');
  }, [asset, workspace, sessionId]);

  function handleError() {
    if (usedFallback || !gateway || !workspace) {
      setFailed(true);
      return;
    }
    setUsedFallback(true);
    gateway
      .request<AssetReply>('session.asset', {
        workspace_path: workspace,
        session_id: sessionId,
        asset,
      })
      .then((reply) => setSrc(`data:${reply.media_type};base64,${reply.base64}`))
      .catch(() => setFailed(true));
  }

  const name = asset.split('/').pop() ?? asset;
  if (failed) return <span className="chat-image-error">图片不可用 · {name}</span>;
  if (!src) return <span className="chat-image-loading">加载图片…</span>;
  return (
    <img
      className="chat-image"
      src={src}
      alt={name}
      loading="lazy"
      onError={handleError}
    />
  );
}
