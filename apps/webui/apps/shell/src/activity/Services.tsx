import { ArrowLeft, ChevronRight, Radio, RefreshCw } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { WorkspaceLink, navigate } from '@icarus/ui';
import { request, UnifiedError } from '../unifiedClient';
import { ReadStatus, time, useRead } from './activityRead';

export const servicesPath = '#/activity/services';

type Service = {
  service_id: string;
  service_name: string;
  url: string;
  enabled: boolean;
  online: boolean;
  allow_user_control: boolean;
  allow_agent_control: boolean;
};
export type ServiceList = { items: Service[] };
type ServiceDetail = {
  service: Service;
  capabilities: { name: string; description: string; parameters: unknown }[];
  last_heartbeat_at: string;
};
type Registration = { service: Service; keys?: Record<string, string> };
const keyTypes = [
  ['service', '服务凭据', '用于心跳、下线和服务自身上报'],
  ['user', '用户凭据', '用于用户接口和经代理发起的调用'],
  ['agent', 'Agent 凭据', '用于 Agent 工具调用'],
] as const;

export function ServiceForm({ service, close }: { service?: Service; close?: () => void }) {
  const [result, setResult] = useState<Registration>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const [action, setAction] = useState<'save' | 'remove' | 'reset'>('save');
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || uncertain || result) return;
    const form = new FormData(event.currentTarget);
    setBusy(true);
    setError('');
    try {
      const signal = AbortSignal.timeout(17000);
      if (service && action === 'remove') {
        await request(`services/${service.service_id}`, signal, undefined, '', 'DELETE');
        navigate(servicesPath);
        return;
      }
      if (service && action === 'reset') {
        const type = form.get('key_type');
        const reset = (await request(`services/${service.service_id}/keys/reset`, signal, {
          key_type: type,
        })) as { key?: unknown };
        if (typeof reset?.key !== 'string' || !reset.key) throw new Error('Missing new key');
        setResult({ service, keys: { [`${type}_key`]: reset.key } });
        return;
      }
      const fields = {
        service_name: String(form.get('name')).trim(),
        url: String(form.get('url')).trim(),
        allow_user_control: form.has('user'),
        allow_agent_control: form.has('agent'),
        ...(service && { enabled: form.has('enabled') }),
      };
      const changes = service
        ? Object.fromEntries(
            Object.entries(fields).filter(
              ([key, value]) => value !== service[key as keyof Service],
            ),
          )
        : fields;
      if (service && !Object.keys(changes).length) {
        close?.();
        return;
      }
      const saved = (await (service
        ? request(`services/${service.service_id}`, signal, changes, '', 'PATCH')
        : request('services', signal, fields))) as Registration;
      const id = saved?.service?.service_id;
      if (
        typeof id !== 'string' ||
        !/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(id) ||
        (service && id !== service.service_id)
      )
        throw new Error('Invalid service receipt');
      if (service && !Object.values(saved.keys ?? {}).some(Boolean)) close?.();
      else setResult(saved);
    } catch (failure) {
      const rejected =
        failure instanceof UnifiedError &&
        [100001, 100002, 100003, 100006, 100007, 300001, 300002, 300003].includes(failure.code);
      setUncertain(!rejected);
      setError(
        rejected
          ? action === 'reset' && failure.code === 300003
            ? '后端拒绝了重置。请检查该服务是否已开通对应权限，以及服务管理的加密配置。'
            : failure.message
          : action === 'reset'
            ? '重置结果未确认，旧凭据可能已失效。请先在调用方核对凭据，再决定是否发起新的重置。'
            : '操作结果未确认，请先到服务列表核对。',
      );
    } finally {
      setBusy(false);
    }
  }
  if (result) {
    const names = keyTypes.map(([type]) => `${type}_key`);
    return (
      <section className="activity-form">
        <h2>{action === 'reset' ? '凭据已重置' : service ? '服务已更新' : '服务已注册'}</h2>
        {names.some((name) => result.keys?.[name]) && (
          <>
            <p>请保存本次签发的凭据，并更新使用该凭据的配置。离开页面后将无法再次查看。</p>
            {names.map(
              (name) =>
                result.keys?.[name] && (
                  <label key={name}>
                    {name}
                    <input readOnly value={result.keys[name]} />
                  </label>
                ),
            )}
          </>
        )}
        {service ? (
          <button className="a-primary" onClick={close}>
            返回服务详情
          </button>
        ) : (
          <WorkspaceLink
            className="a-primary"
            href={servicesPath + '?id=' + result.service.service_id}
          >
            查看服务详情
          </WorkspaceLink>
        )}
      </section>
    );
  }
  return (
    <>
      {!service && <h1>添加连接</h1>}
      <form className="activity-form" onSubmit={save}>
        {action === 'remove' ? (
          <p>移除「{service?.service_name}」的注册并使其凭据失效？</p>
        ) : action === 'reset' ? (
          <>
            <label>
              凭据类型
              <select name="key_type" defaultValue="" required disabled={busy || uncertain}>
                <option value="" disabled>
                  请选择要重置的凭据
                </option>
                {keyTypes.map(([type, label, usage]) => (
                  <option key={type} value={type}>
                    {label}（{usage}）
                  </option>
                ))}
              </select>
            </label>
            <p className="a-note">
              重置后，旧凭据立即失效。请准备更新使用它的进程配置。如果重置的是 WebUI
              自己的用户凭据，需要更新 WebUI 的 <code>ICARUS_SERVICE_USER_KEY</code> 并重启。
            </p>
          </>
        ) : (
          <>
            <label>
              服务名称
              <input
                name="name"
                pattern={String.raw`[a-z0-9_\x2D]{1,128}`}
                title="1–128 位小写字母、数字、下划线或连字符"
                required
                defaultValue={service?.service_name}
                disabled={busy}
              />
            </label>
            <label>
              服务地址
              <input name="url" type="url" defaultValue={service?.url} disabled={busy} />
            </label>
            <label>
              <span>
                <input
                  name="user"
                  type="checkbox"
                  defaultChecked={service?.allow_user_control}
                  disabled={busy}
                />{' '}
                允许用户调用
              </span>
            </label>
            <label>
              <span>
                <input
                  name="agent"
                  type="checkbox"
                  defaultChecked={service?.allow_agent_control}
                  disabled={busy}
                />{' '}
                允许 Agent 调用
              </span>
            </label>
            {service && (
              <label>
                <span>
                  <input
                    name="enabled"
                    type="checkbox"
                    defaultChecked={service.enabled}
                    disabled={busy}
                  />{' '}
                  启用服务
                </span>
              </label>
            )}
          </>
        )}
        {error && <p role="alert">{error}</p>}
        <div className="a-row-actions">
          {uncertain ? (
            action !== 'reset' && (
              <WorkspaceLink className="a-secondary" href={servicesPath}>
                核对服务列表
              </WorkspaceLink>
            )
          ) : (
            <>
              <button className="a-primary" disabled={busy}>
                {action === 'reset'
                  ? '确认重置'
                  : action === 'remove'
                    ? '确认移除'
                    : service
                      ? '保存服务'
                      : '注册服务'}
              </button>
              {service && action === 'save' && (
                <>
                  <button
                    type="button"
                    className="a-secondary"
                    disabled={busy}
                    onClick={() => {
                      setAction('reset');
                      setError('');
                    }}
                  >
                    重置凭据
                  </button>
                  <button
                    type="button"
                    className="a-secondary"
                    disabled={busy}
                    onClick={() => {
                      setAction('remove');
                      setError('');
                    }}
                  >
                    移除服务
                  </button>
                </>
              )}
              {action !== 'save' && (
                <button
                  type="button"
                  className="a-secondary"
                  disabled={busy}
                  onClick={() => {
                    setAction('save');
                    setError('');
                  }}
                >
                  取消
                </button>
              )}
            </>
          )}
          {service && (
            <button type="button" className="a-secondary" disabled={busy} onClick={close}>
              关闭
            </button>
          )}
          {!service && (
            <WorkspaceLink className="a-secondary" href={servicesPath}>
              服务列表
            </WorkspaceLink>
          )}
        </div>
      </form>
    </>
  );
}
function serviceStatus(service: Service) {
  return !service.enabled ? '已停用' : service.online ? '在线' : '离线';
}

function serviceTone(service: Service) {
  return !service.enabled ? 'a-pill-muted' : service.online ? 'a-pill-ok' : 'a-pill-warn';
}

export function ServiceRecord({ id }: { id: string }) {
  const detail = useRead<ServiceDetail>(`services/${id}`);
  const [editing, setEditing] = useState(false);
  const service = detail.data?.service;
  return (
    <>
      <WorkspaceLink className="a-back-link" href={servicesPath}>
        <ArrowLeft size={15} aria-hidden="true" />
        返回服务状态
      </WorkspaceLink>
      <div className="a-row">
        <div className="activity-service-title">
          <h1>{service?.service_name ?? '服务详情'}</h1>
          {service && (
            <span className={`a-pill ${serviceTone(service)}`}>{serviceStatus(service)}</span>
          )}
        </div>
        <button
          className="a-secondary"
          onClick={detail.refresh}
          disabled={editing || detail.refreshing}
        >
          <RefreshCw
            size={15}
            className={detail.refreshing ? 'spinning' : undefined}
            aria-hidden="true"
          />
          {detail.refreshing ? '刷新中' : '刷新'}
        </button>
      </div>
      {!service || !detail.data ? (
        <ReadStatus {...detail} />
      ) : (
        <>
          <dl className="activity-details">
            <dt>状态</dt>
            <dd>
              <span className={`a-pill ${serviceTone(service)}`}>{serviceStatus(service)}</span>
            </dd>
            <dt>服务地址</dt>
            <dd>{service.url || '未配置'}</dd>
            <dt>用户调用</dt>
            <dd>
              <span
                className={`a-pill ${service.allow_user_control ? 'a-pill-ok' : 'a-pill-muted'}`}
              >
                {service.allow_user_control ? '允许' : '未开放'}
              </span>
            </dd>
            <dt>Agent 调用</dt>
            <dd>
              <span
                className={`a-pill ${service.allow_agent_control ? 'a-pill-ok' : 'a-pill-muted'}`}
              >
                {service.allow_agent_control ? '允许' : '未开放'}
              </span>
            </dd>
            <dt>最近心跳</dt>
            <dd>
              {detail.data.last_heartbeat_at ? time(detail.data.last_heartbeat_at) : '暂无心跳'}
            </dd>
          </dl>
          <div className="activity-section-actions">
            <button className="a-secondary" onClick={() => setEditing(!editing)} disabled={editing}>
              管理服务
            </button>
            <WorkspaceLink
              className="a-secondary"
              href={`#/activity/feed?source=${service.service_id}`}
            >
              查看该服务的活动记录
            </WorkspaceLink>
          </div>
          {editing && (
            <ServiceForm
              service={service}
              close={() => {
                setEditing(false);
                detail.refresh();
              }}
            />
          )}
          <h2 className="activity-section-heading">服务能力</h2>
          {!detail.data.capabilities.length && <p className="a-note">暂无已上报的能力。</p>}
          <div className="activity-capabilities">
            {detail.data.capabilities.map((capability) => (
              <details className="activity-capability" key={capability.name}>
                <summary>
                  <strong>{capability.name}</strong>
                </summary>
                <div className="activity-capability-body">
                  {capability.description && <p>{capability.description}</p>}
                  <pre>{JSON.stringify(capability.parameters, null, 2)}</pre>
                </div>
              </details>
            ))}
          </div>
        </>
      )}
    </>
  );
}

export function Services() {
  const list = useRead<ServiceList>('services');
  return (
    <>
      <div className="a-row">
        <h1>服务状态</h1>
        <button className="a-secondary" onClick={list.refresh} disabled={list.refreshing}>
          <RefreshCw
            size={15}
            className={list.refreshing ? 'spinning' : undefined}
            aria-hidden="true"
          />
          {list.refreshing ? '刷新中' : '刷新'}
        </button>
      </div>
      {!list.data ? (
        <ReadStatus {...list} />
      ) : (
        <>
          {!list.data.items.length && <p className="a-note">暂无已注册服务。</p>}
          <ul className="activity-list">
            {list.data.items.map((service) => (
              <li key={service.service_id}>
                <WorkspaceLink
                  className="a-item activity-service-item"
                  href={servicesPath + '?id=' + service.service_id}
                >
                  <Radio size={18} aria-hidden="true" />
                  <span className="activity-service-copy">
                    <strong>{service.service_name}</strong>
                    <small>{service.url || '未配置服务地址'}</small>
                  </span>
                  <span className={`a-pill ${serviceTone(service)}`}>{serviceStatus(service)}</span>
                  <ChevronRight size={16} aria-hidden="true" />
                </WorkspaceLink>
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}
