import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import {
  Brain,
  FolderOpen,
  MessagesSquare,
  PanelLeft,
  Puzzle,
  Radio,
  Search,
  Settings,
  SquarePen,
} from 'lucide-react';
import {
  BrandMark,
  LoadingIndicator,
  navigate,
  transitionLayout,
  useHashLocation,
  useNarrowLayout,
  WorkspaceLink,
} from '@icarus/ui';
import { accountChanged } from '@icarus/ui/gateway';
import { memoryLinks, memoryPaths, memoryRoot, memorySection } from '@icarus/memory-app/navigation';
import {
  readMemories,
  readMemoryDetail,
  request,
  unifiedRequest,
  writeMemory,
} from './unifiedClient';
import { useTheme } from './theme';
import GlobalPanel from './GlobalPanel';
import AccountMenu from './AccountMenu';
import Activity, { activityLinks } from './activity/Activity';

const ChatApp = lazy(() => import('@icarus/chat-app'));
const ServiceMemories = lazy(() => import('@icarus/memory-app/unified'));
const primary = [
  ['chat', '会话', MessagesSquare],
  ['memories', '记忆', Brain],
  ['activity', '观测与交互', Radio],
] as const;
const serviceMemories = memoryRoot;
const legacyMemoryPaths: Record<string, string> = {
  memory: serviceMemories,
  knowledge: `${serviceMemories}?kind=knowledge`,
  people: `${serviceMemories}?view=person`,
};
const memoryAcceptance = import.meta.env.VITE_ICARUS_MEMORY_ACCEPTANCE === '1';
const defaultRoute = memoryAcceptance ? 'memories' : 'chat';
const initial = {
  chat: '#/chat',
  memories: serviceMemories,
  activity: activityLinks[0].href,
};
const tools = [
  ['技能与扩展', Puzzle],
  ['设置', Settings],
] as const;
const previousMemoryPaths: Record<string, string> = {
  '#/memories/graph': `${serviceMemories}/graph`,
  '#/memories/topics': `${serviceMemories}/topics`,
  '#/memories/person': `${serviceMemories}?view=person`,
  '#/memories/object': `${serviceMemories}?view=thing`,
  '#/memories/timeline': `${serviceMemories}?view=timeline`,
  '#/memories/archive': `${serviceMemories}?status=archived`,
  '#/memories/event': `${serviceMemories}?kind=event`,
  '#/memories/rule': `${serviceMemories}?kind=rule`,
  '#/memories/knowledge': `${serviceMemories}?kind=knowledge`,
};

export default function App() {
  const [theme, setTheme] = useTheme();
  const hash = useHashLocation();
  const path = hash.split('?')[0];
  const requested = path.split('/')[1];
  const redirected = Object.hasOwn(legacyMemoryPaths, requested)
    ? legacyMemoryPaths[requested]
    : undefined;
  const route = redirected
    ? 'memories'
    : Object.hasOwn(initial, requested)
      ? (requested as keyof typeof initial)
      : defaultRoute;
  const chatSide = route === 'chat';
  const paths = useRef<Record<keyof typeof initial, string>>({ ...initial }).current;
  const visited = useRef(new Set<string>()).current;
  visited.add(route);
  let nextHash = hash;
  if (route !== requested) nextHash = redirected ?? initial[route];
  else if (route === 'memories' && !memoryPaths.includes(path))
    nextHash = previousMemoryPaths[path] ?? serviceMemories;
  else if (route === 'activity') {
    const activityPage = activityLinks.find(({ href }) => href === path);
    if (!activityPage) nextHash = initial.activity;
    else {
      const params = new URLSearchParams(hash.split('?')[1]);
      const keys = path === initial.activity ? ['id', 'source'] : ['id'];
      for (const key of [...params.keys()]) if (!keys.includes(key)) params.delete(key);
      nextHash = params.size ? `${path}?${params}` : path;
    }
  }
  paths[route] = nextHash;
  const narrow = useNarrowLayout();
  const [expanded, setExpanded] = useState(true);
  const [drawer, setDrawer] = useState(false);
  const open = narrow ? drawer : expanded;
  const toggle = useRef<HTMLButtonElement>(null);
  const chatActions = useRef<{
    newChat: () => void;
    search: () => void;
    topics: () => void;
  } | null>(null);
  const [panel, setPanel] = useState<(typeof tools)[number][0] | null>(null);
  const [accountRevision, setAccountRevision] = useState(0);
  useEffect(() => {
    const refresh = () => setAccountRevision((n) => n + 1);
    window.addEventListener(accountChanged, refresh);
    return () => window.removeEventListener(accountChanged, refresh);
  }, []);
  const close = () => setDrawer(false);
  const goHome = () => {
    close();
    if (route === 'chat') {
      chatActions.current?.newChat();
    } else {
      navigate('#/chat');
    }
  };
  const show = (next: typeof panel) => {
    close();
    setPanel(next);
  };
  const changeSidebar = (value: boolean) => {
    if (narrow) {
      setDrawer(value);
      if (!value) requestAnimationFrame(() => toggle.current?.focus());
    } else transitionLayout(() => setExpanded(value), false);
  };
  useEffect(() => {
    if (nextHash !== hash) navigate(nextHash, true);
    document.title = `Icarus · ${primary.find(([key]) => key === route)?.[1]}`;
  }, [hash, nextHash, route]);
  useEffect(() => {
    if (route !== 'chat' || nextHash !== hash) return;
    const workspace = new URLSearchParams(hash.split('?')[1]).get('workspace');
    const mounted = workspace?.match(/^\/mnt\/([a-z])\/(.+)$/i);
    if (workspace && !mounted) return;
    const controller = new AbortController();
    const read = async () => {
      try {
        const session = await unifiedRequest('session', controller.signal);
        if (controller.signal.aborted || !session || !('workspace' in session)) return;
        const configured = session.workspace;
        if (
          !configured ||
          (mounted &&
            `${mounted[1]}:/${mounted[2]}`.toLowerCase() !==
              configured.replaceAll('\\', '/').replace(/\/$/, '').toLowerCase())
        )
          return;
        navigate('#/chat?' + new URLSearchParams({ workspace: configured }), true);
      } catch {
        // The workspace picker is still available when the backend is unreachable.
      }
    };
    void read();
    window.addEventListener(accountChanged, read);
    return () => {
      controller.abort();
      window.removeEventListener(accountChanged, read);
    };
  }, [hash, nextHash, route]);
  useEffect(() => {
    setDrawer(false);
  }, [route, narrow]);
  useEffect(() => {
    setPanel(null);
  }, [hash]);
  const footer = (
    <footer className="a-tools">
      {tools.map(([title, Icon]) => (
        <button key={title} title={title} aria-label={title} onClick={() => show(title)}>
          <Icon size={18} />
          <span>{title}</span>
        </button>
      ))}
    </footer>
  );
  const sidebarLabel = chatSide
    ? open
      ? '收起会话列表'
      : narrow
        ? '打开会话列表'
        : '展开会话列表'
    : open
      ? '收起侧栏'
      : '展开侧栏';
  const selectedMemorySection = memorySection(paths.memories).key;
  const railNav = chatSide ? (
    <div className="a-rail-nav" role="group" aria-label="会话快捷操作">
      <button
        type="button"
        className="a-rail-primary"
        title="新建会话"
        aria-label="新建会话"
        onClick={() => chatActions.current?.newChat()}
      >
        <SquarePen size={18} />
      </button>
      <button
        type="button"
        title="搜索会话"
        aria-label="搜索会话"
        onClick={() => chatActions.current?.search()}
      >
        <Search size={18} />
      </button>
      <button
        type="button"
        title="按主题浏览"
        aria-label="按主题浏览"
        onClick={() => chatActions.current?.topics()}
      >
        <FolderOpen size={18} />
      </button>
    </div>
  ) : route === 'memories' ? (
    <div className="a-rail-nav" role="group" aria-label="记忆快捷导航">
      {memoryLinks.map(({ href, key, name, icon: Icon }) => (
        <WorkspaceLink key={href} href={href} current={selectedMemorySection === key} title={name}>
          <Icon size={18} />
        </WorkspaceLink>
      ))}
    </div>
  ) : (
    <div className="a-rail-nav" role="group" aria-label="观测与交互快捷导航">
      {activityLinks.map(({ href, name, icon: Icon }) => (
        <WorkspaceLink
          key={href}
          href={href}
          current={paths.activity.split('?')[0] === href}
          title={name}
        >
          <Icon size={18} />
        </WorkspaceLink>
      ))}
    </div>
  );
  const workspace = { footer, close, open };
  const loading = <LoadingIndicator label="正在加载工作台" />;
  return (
    <div className="app-layout a-shell" data-compact={(!narrow && !open) || undefined}>
      <a
        className="skip-link"
        href="#main-content"
        onClick={(event) => {
          event.preventDefault();
          document.getElementById('main-content')?.focus();
        }}
      >
        跳转到主内容
      </a>
      <header
        className="a-header"
        inert={narrow && open && chatSide}
        aria-hidden={narrow && open && chatSide}
      >
        <div className="a-brand">
          <button
            type="button"
            className="brand a-brand-home"
            title="回到新会话"
            aria-label="Icarus，回到新会话"
            onClick={goHome}
          >
            <BrandMark size={34} />
            <img className="icarus-wordmark" src="/icarus-wordmark.svg" alt="Icarus" />
          </button>
          <span className="a-brand-sep" aria-hidden />
          <button
            ref={toggle}
            aria-label={sidebarLabel}
            aria-expanded={open}
            title={sidebarLabel}
            onClick={() => changeSidebar(!open)}
          >
            <PanelLeft size={18} />
          </button>
        </div>
        <nav aria-label="主导航">
          {primary.map(([key, label, Icon]) => (
            <WorkspaceLink key={key} href={paths[key]} current={route === key} onFollow={close}>
              <Icon size={18} />
              {label}
            </WorkspaceLink>
          ))}
        </nav>
        <AccountMenu key={hash} />
      </header>
      <main className="shell-main" id="main-content" tabIndex={-1}>
        {!narrow && (
          <div className="a-rail" data-visible={!open || undefined} inert={open} aria-hidden={open}>
            {railNav}
            {footer}
          </div>
        )}
        <div hidden={!chatSide} className="chat-workspace">
          {(chatSide || visited.has('chat') || panel === '设置') && (
            <Suspense fallback={loading}>
              <ChatApp
                requestEvent={request}
                hash={paths.chat}
                active={route === 'chat'}
                theme={theme}
                onThemeChange={setTheme}
                sidebarOpen={chatSide && open}
                setSidebarOpen={changeSidebar}
                footer={footer}
                settingsOpen={panel === '设置'}
                setSettingsOpen={(value) => show(value ? '设置' : null)}
                readTopics={readMemoryDetail}
                manageTopics={() => navigate(`${serviceMemories}/topics`)}
                actionsRef={chatActions}
              />
            </Suspense>
          )}
        </div>
        {route === 'memories' && (
          <div className="a-workspace">
            <Suspense fallback={loading}>
              <ServiceMemories
                {...workspace}
                hash={paths.memories}
                read={readMemories}
                readDetail={readMemoryDetail}
                write={writeMemory}
                key={accountRevision}
                accountOpen={false}
              />
            </Suspense>
          </div>
        )}
        {route === 'activity' && (
          <div className="a-workspace">
            <Activity {...workspace} hash={paths.activity} />
          </div>
        )}
      </main>
      {panel === '技能与扩展' && <GlobalPanel close={() => show(null)} />}
    </div>
  );
}
