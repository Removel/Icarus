import { CircleUserRound } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import AccountLogin from './AccountLogin';

export default function AccountMenu() {
  const [mode, setMode] = useState<'preview' | 'pinned' | null>(null);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const close = () => setMode(null);

  useEffect(() => {
    if (!mode) return;
    function outside(event: Event) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) close();
    }
    function escape(event: KeyboardEvent) {
      if (event.key !== 'Escape') return;
      if (root.current?.contains(document.activeElement)) trigger.current?.focus();
      close();
    }
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape);
    };
  }, [mode]);

  return (
    <div
      ref={root}
      className="a-account-menu"
      onPointerEnter={(event) => {
        if (event.pointerType === 'mouse') setMode((current) => current ?? 'preview');
      }}
      onPointerLeave={() => {
        if (mode === 'preview' && !root.current?.contains(document.activeElement)) close();
      }}
    >
      <button
        ref={trigger}
        type="button"
        className="a-account-trigger"
        aria-label="账户"
        aria-haspopup="dialog"
        aria-expanded={Boolean(mode)}
        aria-controls={mode ? 'account-popover' : undefined}
        onClick={() => setMode(mode === 'pinned' ? null : 'pinned')}
      >
        <CircleUserRound size={21} aria-hidden />
      </button>
      {mode && (
        <div
          className="a-account-flyout"
          onFocus={() => setMode('pinned')}
          onPointerDown={() => setMode('pinned')}
        >
          <div id="account-popover" role="dialog" aria-label="账户" className="a-account-panel">
            <AccountLogin close={close} />
          </div>
        </div>
      )}
    </div>
  );
}
