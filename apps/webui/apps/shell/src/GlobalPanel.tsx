import { useState } from 'react';
import { Download, Plug, Puzzle, Wrench, X } from 'lucide-react';
import { Sheet } from '@icarus/ui';

const items = [
  { label: 'Skill 配置', description: '查看技能说明、参数与启用状态。', icon: Wrench },
  { label: 'MCP 服务', description: '管理外部工具连接和授权。', icon: Plug },
  { label: '插件', description: '管理已安装插件及运行配置。', icon: Puzzle },
  { label: '安装扩展', description: '选择扩展来源并检查权限。', icon: Download },
];

export default function GlobalPanel({ close }: { close: () => void }) {
  const [current, setCurrent] = useState(items[0]);
  return (
    <Sheet title="技能与扩展" close={close} className="a-settings-sheet">
      <div className="a-settings-dialog">
        <div className="a-settings-head">
          <h2>技能与扩展</h2>
          <button
            type="button"
            className="a-settings-close"
            onClick={close}
            title="关闭技能与扩展"
            aria-label="关闭技能与扩展"
          >
            <X size={18} aria-hidden="true" />
          </button>
        </div>
        <div className="a-settings-layout">
          <nav className="a-settings-nav" aria-label="技能与扩展导航">
            {items.map((item) => (
              <button
                type="button"
                key={item.label}
                aria-pressed={current === item}
                className={current === item ? 'on' : ''}
                onClick={() => setCurrent(item)}
              >
                <item.icon size={16} />
                <span>{item.label}</span>
              </button>
            ))}
          </nav>
          <div className="a-settings-content">
            <div className="a-settings-preview-card">
              <span className="a-pill a-pill-muted">暂未接入服务</span>
              <p>{current.description}</p>
              {current.label === '安装扩展' && (
                <button className="a-secondary" disabled>
                  安装扩展
                </button>
              )}
            </div>
          </div>
        </div>
      </div>
    </Sheet>
  );
}
