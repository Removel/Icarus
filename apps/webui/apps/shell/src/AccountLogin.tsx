import { Brain, ChevronRight } from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import { accountChanged } from '@icarus/ui/gateway';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { unifiedRequest, UnifiedError, type UnifiedAction } from './unifiedClient';

type State = 'loading' | 'disabled' | 'signedOut' | 'signedIn' | 'unavailable';

export default function AccountLogin({ close }: { close: () => void }) {
  const [state, setState] = useState<State>('loading');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [total, setTotal] = useState<number>();
  const pending = useRef<AbortController | null>(null);

  async function run(action: UnifiedAction, body?: object) {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    setError('');
    setTotal(undefined);
    try {
      const data = await unifiedRequest(action, controller.signal, body);
      if (controller.signal.aborted) return;
      if (data && 'enabled' in data) {
        setState(!data.enabled ? 'disabled' : data.signedIn ? 'signedIn' : 'signedOut');
      } else if (data && 'total' in data) {
        setTotal(data.total);
      } else {
        setState(action === 'login' ? 'signedIn' : 'signedOut');
        window.dispatchEvent(new Event(accountChanged));
      }
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (action === 'session' || action === 'logout') setState('unavailable');
      if (cause instanceof UnifiedError) {
        if (action === 'memory-check' && cause.expired) setState('signedOut');
      }
      setError(
        action === 'logout'
          ? '未能确认服务端退出结果。请重新检查登录状态。'
          : cause instanceof UnifiedError
            ? cause.message
            : '无法读取服务响应，请稍后重试。',
      );
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  useEffect(() => {
    void run('session');
    return () => pending.current?.abort();
  }, []);

  function login(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = new FormData(event.currentTarget);
    void run('login', {
      username: form.get('username'),
      password: form.get('password'),
    });
  }

  if (state === 'loading') return <p role="status">正在检查登录状态…</p>;
  if (state === 'disabled')
    return <p className="a-note">请先配置 Service Manage 和 WebUI 本地账号。</p>;
  return (
    <div className="a-account-panel">
      {state === 'signedOut' && (
        <form className="a-account-form" onSubmit={login} method="post">
          <label>
            用户名
            <input
              name="username"
              autoComplete="username"
              placeholder="输入本地账号"
              required
              maxLength={64}
            />
          </label>
          <label>
            密码
            <input
              name="password"
              type="password"
              autoComplete="current-password"
              placeholder="输入登录密码"
              required
            />
          </label>
          <button className="a-primary" disabled={busy}>
            {busy ? '正在登录…' : '登录 WebUI'}
          </button>
        </form>
      )}
      {state === 'signedIn' && (
        <>
          <div className="a-account-status">
            <span className="a-pill a-pill-ok">在线</span>
            <div>
              <strong>已登录 WebUI。</strong>
              <small>已建立服务端访问会话</small>
            </div>
          </div>
          <WorkspaceLink className="a-item" href="#/memories/service" onFollow={close}>
            <Brain size={18} aria-hidden="true" />
            <span>
              <strong>查看服务端记忆</strong>
            </span>
            <ChevronRight size={16} aria-hidden="true" />
          </WorkspaceLink>
          <div className="a-row-actions a-account-actions">
            <button className="a-primary" disabled={busy} onClick={() => void run('memory-check')}>
              检查记忆连接
            </button>
            <button className="a-secondary" disabled={busy} onClick={() => void run('logout')}>
              退出登录
            </button>
          </div>
          <p role="status">
            {busy
              ? '正在请求服务…'
              : total !== undefined
                ? `连接正常，服务端有 ${total} 条活跃记忆。`
                : '仅检查读取权限，不会修改记忆。'}
          </p>
        </>
      )}
      {error && <p role="alert">{error}</p>}
      {state === 'unavailable' && (
        <button className="a-secondary" disabled={busy} onClick={() => void run('session')}>
          重新检查登录状态
        </button>
      )}
    </div>
  );
}
