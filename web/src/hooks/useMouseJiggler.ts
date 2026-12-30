import { useCallback, useEffect } from 'react';
import { atom, useAtomValue, useStore } from 'jotai';
import { useTranslation } from 'react-i18next';

import * as api from '@/api/vm.ts';
import { feedback } from '@/lib/feedback.tsx';
import { pointerModeDeviceStatusAtom } from '@/jotai/mouse.ts';

type Mode = 'relative' | 'absolute';
type Duration = { maxSeconds: number };
type Command = 'refresh' | 'enable' | 'toggle' | 'disable' | Mode | Duration;
type Config = {
  enabled: boolean;
  mode: Mode;
  maxSeconds: number;
  remainingMs: number;
  sampledAt: number;
  blockedByPointerMode?: boolean;
};

const configAtom = atom<Config | null>(null);
// The running deadline belongs to the device. Only this page remembers a pause.
const idleMsAtom = atom(8 * 60 * 60 * 1000);
const writerAtom = atom<{ done: Promise<void> } | null>(null);
const draftAtom = atom<Duration | null>(null);
const requestAtom = atom(0);

export function useMouseJiggler(observe = true) {
  const store = useStore();
  const config = useAtomValue(configAtom);
  const idleMs = useAtomValue(idleMsAtom);
  const pointer = useAtomValue(pointerModeDeviceStatusAtom);
  const blocked = pointer.ready
    ? !!pointer.singleEndpoint &&
      (pointer.mode === 'touch-screen' || pointer.mode === 'digitizer-stylus')
    : !!config?.blockedByPointerMode;
  const writer = useAtomValue(writerAtom);
  const draft = useAtomValue(draftAtom);
  const { t } = useTranslation();

  const update = useCallback(
    async (command: Command) => {
      const edit = typeof command === 'object' ? command : null;
      if (edit) store.set(draftAtom, edit);
      let previous;
      while ((previous = store.get(writerAtom))) {
        if (command === 'refresh') return;
        await previous.done;
      }
      const current = store.get(configAtom);
      if (edit && !current?.enabled) {
        store.set(idleMsAtom, edit.maxSeconds * 1000);
        store.set(draftAtom, null);
        return;
      }
      const request = store.get(requestAtom) + 1;
      store.set(requestAtom, request);

      function requestStatus() {
        if (command === 'refresh') return api.getMouseJiggler();
        if (typeof command === 'object') return api.setMouseJiggler(command);
        if (command === 'relative' || command === 'absolute') {
          return api.setMouseJiggler({ enabled: true, mode: command });
        }
        if (command === 'enable' || (command === 'toggle' && !current?.enabled)) {
          return api.setMouseJiggler({ startMs: store.get(idleMsAtom) });
        }
        return api.setMouseJiggler({ enabled: false });
      }

      async function send() {
        try {
          const rsp = await requestStatus();
          if (store.get(requestAtom) !== request) return;
          if (rsp.code === -3) {
            feedback.error(t('settings.device.mouseJiggler.noMouse'), { key: 'mouse-jiggler' });
            return;
          }
          if (rsp.code !== 0 || typeof rsp.data?.enabled !== 'boolean') throw new Error(rsp.msg);
          if (rsp.data.pausedMs != null) {
            store.set(idleMsAtom, rsp.data.pausedMs);
          } else if (rsp.data.enabled) {
            // A run that finishes naturally can be repeated in the same tab.
            store.set(idleMsAtom, rsp.data.maxSeconds * 1000);
          }
          store.set(configAtom, { ...rsp.data, sampledAt: performance.now() });
        } catch {
          feedback.error(t('error.title'), { key: 'mouse-jiggler' });
        } finally {
          if (edit && store.get(draftAtom) === edit) store.set(draftAtom, null);
          if (command !== 'refresh') store.set(writerAtom, null);
        }
      }
      const done = Promise.resolve().then(send);
      if (command !== 'refresh') store.set(writerAtom, { done });
      await done;
    },
    [store, t]
  );

  useEffect(() => {
    if (!observe) return;
    const refresh = () => void update('refresh');
    refresh();
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, [observe, update]);

  useEffect(() => {
    if (!observe || !config?.enabled || !config.maxSeconds) return;
    const timer = window.setTimeout(
      () => void update('refresh'),
      Math.min(config.remainingMs + 100, 2_147_483_647)
    );
    return () => window.clearTimeout(timer);
  }, [config, observe, update]);

  const maxSeconds =
    draft?.maxSeconds ?? (config?.enabled ? config.maxSeconds : Math.ceil(idleMs / 1000));
  return { config, blocked, busy: !!writer, maxSeconds, editingDuration: draft !== null, update };
}
