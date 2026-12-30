import { useEffect, useLayoutEffect, useReducer, useRef, useState } from 'react';
import { MousePointerClickIcon } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import { formatJigglerDuration, parseJigglerDuration } from '@/lib/jiggler-duration.ts';
import { useMouseJiggler } from '@/hooks/useMouseJiggler.ts';
import { MenuItem } from '@/components/menu-item.tsx';

export function MouseJigglerButton() {
  const { t } = useTranslation();
  const { config, blocked, busy, maxSeconds, editingDuration, update } = useMouseJiggler();
  const [open, setOpen] = useState(false);
  const [focused, setFocused] = useState(false);
  const [draft, setDraft] = useState<string | null>(null);
  const field = useRef<HTMLInputElement>(null);
  const cancel = useRef(false);
  const [, tick] = useReducer((value: number) => value + 1, 0);
  const active = !!config?.enabled;
  const editing = draft !== null;
  const parsed = editing ? parseJigglerDuration(draft) : null;
  const invalid = editing && parsed === null;

  useEffect(() => {
    if (!open || !active || !maxSeconds || editing) return;
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [open, active, maxSeconds, editing]);

  const seconds =
    config?.enabled && !editingDuration
      ? Math.max(0, Math.ceil((config.remainingMs - (performance.now() - config.sampledAt)) / 1000))
      : (maxSeconds ?? 0);
  const display = maxSeconds === 0 ? (focused ? '0' : '∞') : formatJigglerDuration(seconds);

  // Updating the input value on each tick clears the browser's selection.
  useLayoutEffect(() => {
    if (focused && !editing) field.current?.select();
  }, [focused, editing, display]);

  return (
    <MenuItem
      title={t('settings.device.mouseJiggler.title')}
      icon={
        <MousePointerClickIcon
          size={18}
          className={active && !blocked ? 'text-green-400' : undefined}
        />
      }
      action={{
        pressed: active,
        disabled: busy || !config || (blocked && !active),
        toggle: () => void update('toggle')
      }}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) void update('refresh');
        else field.current?.blur();
      }}
      content={
        <div
          className="flex flex-col gap-1"
          onKeyDown={(event) => event.stopPropagation()}
          onKeyUp={(event) => event.stopPropagation()}
          onPaste={(event) => event.stopPropagation()}
        >
          {blocked && <span role="status">{t('settings.device.mouseJiggler.noMouse')}</span>}
          <label className="flex items-center gap-2 text-xs text-neutral-300">
            <input
              ref={field}
              aria-invalid={invalid}
              className="box-border shrink-0 rounded border border-solid border-neutral-600 bg-neutral-900 px-2 py-1 text-center font-mono text-sm tabular-nums text-neutral-100 outline-none focus:border-blue-400 aria-[invalid=true]:border-red-400"
              style={{
                width: `calc(${Math.max(8, (draft ?? display).length)}ch + 1.25rem)`,
                maxWidth: '19ch'
              }}
              value={draft ?? display}
              disabled={!config}
              autoComplete="off"
              spellCheck={false}
              enterKeyHint="done"
              onFocus={() => {
                cancel.current = false;
                setFocused(true);
              }}
              onChange={(event) => setDraft(event.target.value)}
              onKeyDown={(event) => {
                if (event.nativeEvent.isComposing) return;
                if (event.key === 'Escape' || event.key === 'Enter') {
                  event.preventDefault();
                  if (event.key === 'Enter' && invalid) return;
                  cancel.current = event.key === 'Escape';
                  event.currentTarget.blur();
                }
              }}
              onBlur={() => {
                setFocused(false);
                setDraft(null);
                if (!cancel.current && parsed !== null && parsed !== maxSeconds) {
                  void update({ maxSeconds: parsed });
                }
              }}
            />
            {t('settings.device.mouseJiggler.remaining')}
          </label>
        </div>
      }
    />
  );
}
