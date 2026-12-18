import { Download, PackageCheck, Plug, Radio, Rss, Send } from 'lucide-react';
import { useState } from 'react';
import { Workspace, WorkspaceLink, navigate, type WorkspaceProps } from '@icarus/ui';
import { EventRecord, Feed, SubmitEvent, feedPath, idPattern, sendPath } from './Events';
import { ServiceForm, ServiceRecord, Services, servicesPath } from './Services';
import './activity.css';

export const activityLinks = [
  { href: feedPath, name: '动态', icon: Rss, group: '' },
  { href: sendPath, name: '发送指令', icon: Send, group: '' },
  { href: '#/activity/connect', name: '添加连接', icon: Plug, group: '' },
  { href: servicesPath, name: '服务状态', icon: Radio, group: '服务' },
  { href: '#/activity/discover', name: '发现与安装', icon: Download, group: '平台管理' },
  { href: '#/activity/installed', name: '已安装', icon: PackageCheck, group: '平台管理' },
] as const;

const [feed] = activityLinks;
const connectPath = '#/activity/connect';
export default function Activity({ hash, ...workspace }: WorkspaceProps) {
  const [path, query] = hash.split('?');
  const page = activityLinks.find(({ href }) => href === path) ?? feed;
  const params = new URLSearchParams(query);
  const id = params.get('id') ?? '';
  const source = params.get('source') ?? '';
  const [queued, setQueued] = useState('');
  return (
    <Workspace
      {...workspace}
      title="观测与交互"
      sidebar={activityLinks.map(({ href, name, icon: Icon, group }, index) => (
        <div key={href}>
          {group && group !== activityLinks[index - 1]?.group && <h3>{group}</h3>}
          <WorkspaceLink current={href === page.href} href={href} onFollow={workspace.close}>
            <Icon size={18} />
            {name}
          </WorkspaceLink>
        </div>
      ))}
    >
      <div className="activity-page">
        {(id && !idPattern.test(id)) || (source && !idPattern.test(source)) ? (
          <p role="alert">链接中的记录 ID 无效。</p>
        ) : page.href === sendPath ? (
          <SubmitEvent
            onQueued={(eventId) => {
              setQueued(eventId);
              navigate(feed.href + '?id=' + eventId);
            }}
          />
        ) : page.href === connectPath ? (
          <ServiceForm />
        ) : page.href === servicesPath ? (
          id ? (
            <ServiceRecord key={id} id={id} />
          ) : (
            <Services />
          )
        ) : page === feed ? (
          id ? (
            <EventRecord key={id} id={id} queued={id === queued} />
          ) : (
            <Feed key={source} initialSource={source} />
          )
        ) : (
          <>
            <div className="a-row">
              <h1>{page.name}</h1>
              <span className="a-pill a-pill-muted">暂未接入</span>
            </div>
            <div className="a-note">
              <p>当前后端尚未提供平台目录和安装记录接口。</p>
              <WorkspaceLink className="a-secondary" href={feedPath}>
                返回动态
              </WorkspaceLink>
            </div>
          </>
        )}
      </div>
    </Workspace>
  );
}
