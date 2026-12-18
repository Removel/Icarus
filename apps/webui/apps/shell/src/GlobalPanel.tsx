import { useState, type ComponentType } from 'react';
import {
  Download,
  FolderOpen,
  Laptop,
  LogIn,
  Plug,
  Puzzle,
  QrCode,
  Shield,
  Smartphone,
  User,
  Wrench,
  X,
} from 'lucide-react';
import AccountLogin from './AccountLogin';
import { Sheet } from '@icarus/ui';

type PanelItem = { label: string; description: string; icon: ComponentType<{ size?: number }> };

const panels: Record<string, PanelItem[]> = {
  技能与扩展: [
    { label: 'Skill 配置', description: '查看技能说明、参数与启用状态。', icon: Wrench },
    { label: 'MCP 服务', description: '管理外部工具连接和授权。', icon: Plug },
    { label: '插件', description: '管理已安装插件及运行配置。', icon: Puzzle },
    { label: '安装扩展', description: '选择扩展来源并检查权限。', icon: Download },
  ],
  我的设备: [
    { label: '执行设备', description: '查看已配对的执行设备及可用工具。', icon: Laptop },
    {
      label: '登录设备',
      description: '查看登录过的客户端，撤销不再使用的登录。',
      icon: Smartphone,
    },
    {
      label: '配对设备',
      description: '在执行端获取配对码，核对设备和权限后确认配对。',
      icon: QrCode,
    },
  ],
  账户: [
    { label: '登录', description: '', icon: LogIn },
    { label: '个人资料', description: '查看当前账户资料。', icon: User },
    { label: '账户与安全', description: '管理登录状态和账户安全。', icon: Shield },
    { label: '登录设备', description: '查看登录过的客户端。', icon: Smartphone },
  ],
  会话主题: [{ label: '未分类', description: '会话主题功能暂未接入服务。', icon: FolderOpen }],
};

export type Panel = '技能与扩展' | '我的设备' | '账户' | '会话主题';

export default function GlobalPanel({ name, close }: { name: Panel; close: () => void }) {
  const items = panels[name];
  const [tab, setTab] = useState(items[0].label);
  const current = items.find((item) => item.label === tab) ?? items[0];
  return (
    <Sheet title={name} close={close} className="a-settings-sheet">
      <div className="a-settings-dialog">
        <div className="a-settings-head">
          <h2>{name}</h2>
          <button
            type="button"
            className="a-settings-close"
            onClick={close}
            title={`关闭${name}`}
            aria-label={`关闭${name}`}
          >
            <X size={18} aria-hidden="true" />
          </button>
        </div>
        <div className="a-settings-layout">
          <nav className="a-settings-nav" aria-label={`${name}导航`}>
            {items.map((item) => {
              const Icon = item.icon;
              return (
                <button
                  type="button"
                  key={item.label}
                  aria-pressed={current.label === item.label}
                  className={current.label === item.label ? 'on' : ''}
                  onClick={() => setTab(item.label)}
                >
                  <Icon size={16} />
                  <span>{item.label}</span>
                </button>
              );
            })}
          </nav>
          <div className="a-settings-content">
            {current.label === '登录' ? (
              <AccountLogin close={close} />
            ) : (
              <div className="a-settings-preview-card">
                <span className="a-pill a-pill-muted">
                  {name === '会话主题' ? '功能规划中' : '暂未接入服务'}
                </span>
                <p>{current.description}</p>
                {current.label === '配对设备' && (
                  <button className="a-secondary" disabled>
                    确认配对
                  </button>
                )}
                {current.label === '安装扩展' && (
                  <button className="a-secondary" disabled>
                    安装扩展
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </Sheet>
  );
}
