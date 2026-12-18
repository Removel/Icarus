// Adapted from dswui SettingsDialog, SettingsNav and GeneralSection @ 3eaf631.
import { useState, type ReactNode } from 'react';
import { IconClose, IconFile, IconMonitor, IconMoon, IconSettings, IconSun } from './dswui/Icons';
import ChatDialog from './ChatDialog';
import ChatServerSettings from './ChatServerSettings';
import type { Gateway } from './gateway';
import { Bell, Bot, LockKeyhole, Palette, SlidersHorizontal, Wrench } from 'lucide-react';
import { Select } from '@icarus/ui';

export type ChatTheme = 'light' | 'dark' | 'system';
export type ChatSettingsProps = {
  theme: ChatTheme;
  onThemeChange: (theme: ChatTheme) => void;
};

export default function ChatSettings({
  open,
  onClose,
  theme,
  onThemeChange,
  connectionForm,
  enterToSend,
  setEnterToSend,
  fontSize,
  setFontSize,
  wide,
  setWide,
  gateway,
  deepSearch,
  setDeepSearch,
}: ChatSettingsProps & {
  open: boolean;
  onClose: () => void;
  connectionForm: ReactNode;
  enterToSend: boolean;
  setEnterToSend: (value: boolean) => void;
  fontSize: number;
  setFontSize: (value: number) => void;
  wide: boolean;
  setWide: (value: boolean) => void;
  gateway?: Gateway;
  deepSearch: boolean;
  setDeepSearch: (value: boolean) => void;
}) {
  const [tab, setTab] = useState('general');
  const items = [
    { id: 'general', label: '通用设置', icon: IconSettings },
    { id: 'workspace', label: '工作区', icon: IconFile },
    { id: 'agent', label: 'Agent 与工具', icon: Bot },
    { id: 'models', label: '模型配置', icon: SlidersHorizontal },
    { id: 'personal', label: '个性化', icon: Palette, preview: '自定义称呼和回复偏好' },
    { id: 'notifications', label: '通知', icon: Bell, preview: '任务完成提醒和平台通知' },
    { id: 'privacy', label: '隐私与数据', icon: LockKeyhole, preview: '数据导出和保留期限设置' },
    { id: 'advanced', label: '高级', icon: Wrench, preview: '客户端诊断和实验功能' },
  ];
  const preview = items.find((item) => item.id === tab)?.preview;
  return (
    <ChatDialog open={open} label="设置" onClose={onClose}>
      <div className="dialog settings-dialog">
        <div className="dialog-head">
          <h2 id="settings-title">系统设置</h2>
          <button className="icon-btn" onClick={onClose} title="关闭设置" aria-label="关闭设置">
            <IconClose />
          </button>
        </div>
        <div className="dialog-body">
          <div className="settings-layout">
            <div className="settings-nav">
              {items.map((item) => (
                <button
                  key={item.id}
                  aria-pressed={tab === item.id}
                  className={tab === item.id ? 'on' : ''}
                  onClick={() => setTab(item.id)}
                >
                  <item.icon />
                  {item.label}
                </button>
              ))}
            </div>
            <div className="settings-content">
              {tab === 'general' && (
                <>
                  <div className="theme-setting">
                    <div className="txt">主题</div>
                    <div className="theme-choices" role="group" aria-label="主题">
                      {(
                        [
                          { value: 'light', label: '浅色', icon: IconSun },
                          { value: 'dark', label: '深色', icon: IconMoon },
                          { value: 'system', label: '跟随系统', icon: IconMonitor },
                        ] as const
                      ).map((item) => (
                        <button
                          key={item.value}
                          className={`theme-choice ${theme === item.value ? 'on' : ''}`}
                          aria-pressed={theme === item.value}
                          onClick={() => onThemeChange(item.value)}
                        >
                          <item.icon />
                          {item.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="setting-row">
                    <div className="txt">发送方式</div>
                    <div className="seg" role="group" aria-label="发送方式">
                      <button
                        className={enterToSend ? 'on' : ''}
                        onClick={() => setEnterToSend(true)}
                      >
                        Enter 发送
                      </button>
                      <button
                        className={!enterToSend ? 'on' : ''}
                        onClick={() => setEnterToSend(false)}
                      >
                        Ctrl + Enter 发送
                      </button>
                    </div>
                  </div>
                  <label className="setting-row">
                    <span className="txt">对话字号</span>
                    <Select
                      aria-label="对话字号"
                      value={String(fontSize)}
                      onChange={(value) => setFontSize(Number(value))}
                      optionList={[14, 16, 18, 20].map((size) => ({
                        value: String(size),
                        label: `${size} px`,
                      }))}
                    />
                  </label>
                  <div className="setting-group-with-note">
                    <label className="setting-row">
                      <span className="txt">深度检索（多页）</span>
                      <input
                        type="checkbox"
                        aria-label="深度检索（多页）"
                        checked={deepSearch}
                        onChange={(event) => setDeepSearch(event.target.checked)}
                      />
                    </label>
                    <p className="search-cost settings-subnote">
                      开启联网后按问题需要检索，问候、改写和计算等直接回答。实际检索时默认 2
                      条查询、最多 3 页；深度模式最多 5 条查询、6 页。按 $0.75/1000
                      次成功请求估算，约 $0.00375/轮或
                      $0.006–0.00825/轮，另计模型费用。失败、空结果与超时不计检索费。
                    </p>
                  </div>
                  <label className="setting-row">
                    <span className="txt">宽版对话</span>
                    <input
                      type="checkbox"
                      aria-label="宽版对话"
                      checked={wide}
                      onChange={(event) => setWide(event.target.checked)}
                    />
                  </label>
                </>
              )}
              {preview && (
                <div className="settings-preview-card">
                  <span className="settings-preview-badge">暂未接入</span>
                  <p>{preview}尚未接入。</p>
                </div>
              )}
              {tab === 'workspace' && connectionForm}
              {(tab === 'agent' || tab === 'models') && (
                <ChatServerSettings gateway={gateway} tab={tab} />
              )}
            </div>
          </div>
        </div>
      </div>
    </ChatDialog>
  );
}
