import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { navigate } from './navigation';
import { NavigationDrawer, useNarrowLayout } from './navigation-drawer';

export function WorkspaceLink({
  href,
  current,
  children,
  onFollow,
  replace = false,
  className,
  title,
}: {
  href: string;
  current?: boolean;
  children: ReactNode;
  onFollow?: () => void;
  replace?: boolean;
  className?: string;
  title?: string;
}) {
  return (
    <a
      href={href}
      className={className}
      title={title}
      aria-label={title}
      aria-current={current ? 'page' : undefined}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onFollow?.();
        navigate(href, replace);
      }}
    >
      {children}
    </a>
  );
}

export type WorkspaceProps = { hash: string; open: boolean; close: () => void; footer: ReactNode };

export function Workspace({
  open,
  close,
  footer,
  sidebar,
  title,
  children,
}: Omit<WorkspaceProps, 'hash'> & { sidebar: ReactNode; title: string; children: ReactNode }) {
  const narrow = useNarrowLayout();
  const side = (
    <aside
      className="a-side"
      aria-label={title}
      inert={!narrow && !open}
      data-collapsed={(!narrow && !open) || undefined}
    >
      <nav aria-label={title}>{sidebar}</nav>
      {footer}
    </aside>
  );
  return (
    <>
      {narrow ? (
        <NavigationDrawer title={title} open={open} onClose={close}>
          {side}
        </NavigationDrawer>
      ) : (
        side
      )}
      <div className="a-scroll">
        <div className="a-page">{children}</div>
      </div>
    </>
  );
}

export function Sheet({
  title,
  close,
  children,
  drawer = false,
  className = '',
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  drawer?: boolean;
  className?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    // Open on the named dialog; the first Tab reaches Close.
    dialog.showModal();
    dialog.focus({ preventScroll: true });
    return () => dialog.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className={['a-sheet', drawer && 'a-drawer', className].filter(Boolean).join(' ')}
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault();
        close();
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) close();
      }}
    >
      <div className="a-sheet-body">
        <div className="a-row">
          <h2>{title}</h2>
          <button aria-label={`关闭${title}`} onClick={close}>
            <X size={18} />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  );
}
