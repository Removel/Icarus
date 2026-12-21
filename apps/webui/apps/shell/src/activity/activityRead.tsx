import { Loader2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { accountChanged } from '@icarus/ui/gateway';
import { request, UnifiedError } from '../unifiedClient';

type ReadPath = 'events' | 'services' | `events/${string}` | `services/${string}`;

export function message(error: unknown) {
  return error instanceof UnifiedError ? error.message : '无法读取服务响应，请重试。';
}

export function useRead<T>(path: ReadPath, query = '', interval = 0) {
  const [version, setVersion] = useState(0);
  const refresh = () => setVersion((value) => value + 1);
  const resource = `${path}${query}`;
  const key = `${resource}:${version}`;
  const [state, setState] = useState<{
    resource: string;
    key: string;
    data?: T;
    error?: unknown;
  }>();
  useEffect(() => {
    window.addEventListener(accountChanged, refresh);
    return () => window.removeEventListener(accountChanged, refresh);
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await request(path, controller.signal, undefined, query);
        if (!result || typeof result !== 'object') throw new Error('Invalid response');
        if (!controller.signal.aborted) setState({ resource, key, data: result as T });
      } catch (error) {
        if (!controller.signal.aborted)
          setState((prev) => ({
            resource,
            key,
            data: prev?.resource === resource ? prev.data : undefined,
            error,
          }));
      } finally {
        if (!controller.signal.aborted && interval > 0) timer = setTimeout(load, interval);
      }
    }
    void load();
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [path, query, resource, key, interval]);
  const sameResource = state?.resource === resource;
  return {
    data: sameResource ? state.data : undefined,
    error: state?.key === key ? state.error : undefined,
    refreshing: state?.key !== key,
    refresh,
  };
}

export function ReadStatus({ error, refresh }: { error: unknown; refresh: () => void }) {
  return error ? (
    <div className="a-note">
      <p role="alert">{message(error)}</p>
      <button className="a-secondary" onClick={refresh}>
        重新读取
      </button>
    </div>
  ) : (
    <div className="a-inline-loading" role="status">
      <Loader2 size={18} className="spinning" aria-hidden="true" />
      <span>正在读取…</span>
    </div>
  );
}

export function time(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? value : date.toLocaleString();
}
