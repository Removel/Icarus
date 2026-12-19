import { Activity, Brain, CircleUserRound, LogOut } from 'lucide-react';
import { WorkspaceLink } from '@icarus/ui';
import { accountChanged } from '@icarus/ui/gateway';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { unifiedRequest, UnifiedError, type UnifiedAction } from './unifiedClient';

type State = 'loading' | 'disabled' | 'signedOut' | 'signedIn' | 'unavailable';

export default function AccountLogin({ close }: { close: () => void }) {
  const [state, setState] = useState<State>('loading');
  const [username, setUsername] = useState('');
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [total, setTotal] = useState<number>();
  const pending = useRef<AbortController | null>(null);

  async function run(action: UnifiedAction, body?: { username: string; password: string }) {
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
        setUsername(data.username ?? '');
      } else if (data && 'total' in data) {
        setTotal(data.total);
      } else {
        setState(action === 'login' ? 'signedIn' : 'signedOut');
        setUsername(body?.username ?? '');
        setEditing(false);
        window.dispatchEvent(new Event(accountChanged));
      }
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (action === 'session' || action === 'logout') setState('unavailable');
      if (action === 'memory-check' && cause instanceof UnifiedError && cause.expired) {
        setState('signedOut');
        setUsername('');
        window.dispatchEvent(new Event(accountChanged));
      }
      setError(
        action === 'logout'
          ? '未能确认退出结果，请重新检查登录状态。'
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
      username: String(form.get('username')),
      password: String(form.get('password')),
    });
  }

  if (state === 'loading') return <p role="status">正在检查登录状态…</p>;
  if (state === 'disabled') return <p>请先配置 Service Manage 和 WebUI 本地账号。</p>;
  const signedIn = state === 'signedIn';
  return (
    <>
      {state !== 'unavailable' && (
        <div className="a-account-status">
          <CircleUserRound size={28} aria-hidden />
          <div>
            <strong>{signedIn ? username || '本地账户' : '未登录'}</strong>
            {signedIn && <small>已登录</small>}
          </div>
          {!signedIn && !editing && (
            <button type="button" className="a-primary" onClick={() => setEditing(true)}>
              登录
            </button>
          )}
        </div>
      )}
      {state === 'signedOut' && editing && (
        <form className="a-account-form" onSubmit={login} method="post">
          <label>
            用户名
            <input
              autoFocus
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
      {signedIn && (
        <div className="a-account-actions">
          <WorkspaceLink href="#/memories/service" onFollow={close}>
            <Brain size={16} aria-hidden />
            查看服务端记忆
          </WorkspaceLink>
          <button disabled={busy} onClick={() => void run('memory-check')}>
            <Activity size={16} aria-hidden />
            检查记忆连接
          </button>
          {total !== undefined && <p role="status">连接正常，服务端有 {total} 条活跃记忆。</p>}
          <button disabled={busy} onClick={() => void run('logout')}>
            <LogOut size={16} aria-hidden />
            退出登录
          </button>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
      {state === 'unavailable' && (
        <button onClick={() => void run('session')}>重新检查登录状态</button>
      )}
    </>
  );
}
