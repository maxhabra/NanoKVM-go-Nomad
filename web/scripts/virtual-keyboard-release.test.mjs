import assert from 'node:assert/strict';
import test from 'node:test';

import { loadInputRouter } from './input-router-fixture.mjs';
import { loadModule } from './test-module.mjs';

test('virtual keyboard releases once on close or unmount while open', () => {
  const router = loadInputRouter();
  const refs = [];
  const cleanups = [];
  let open;
  let mounted = false;
  let refIndex;
  const noop = () => {};
  const { VirtualKeyboard } = loadModule('src/pages/desktop/virtual-keyboard/index.tsx', {
    react: {
      useState: (initial) => [initial, noop],
      useRef: (current) => (refs[refIndex++] ??= { current }),
      useEffect(effect, deps) {
        if (!deps.length && mounted) return;
        const cleanup = effect();
        if (cleanup) cleanups.push(cleanup);
      }
    },
    jotai: { useAtom: () => [open, noop], useAtomValue: () => false },
    '@/lib/input-router.ts': router,
    '@/lib/localstorage.ts': { getKeyboardSystem: noop, getKeyboardLanguage: noop },
    '@/lib/keymap.ts': loadModule('src/lib/keymap.ts'),
    './virtual-keys.ts': loadModule('src/pages/desktop/virtual-keyboard/virtual-keys.ts'),
    '@/jotai/keyboard.ts': {},
    '@/jotai/preview.ts': {},
    '@/lib/layers.ts': {},
    '@/components/ui/button-base.tsx': {},
    '@/assets/styles/keyboard.css': {},
    '@/i18n/languages.ts': [],
    '@/i18n/locale.ts': { getAntdLocale: noop },
    'react-i18next': { useTranslation: () => ({ i18n: {} }) },
    'react-responsive': { useMediaQuery: () => true },
    'react-simple-keyboard': {},
    'react-simple-keyboard/build/css/index.css': {},
    'lucide-react': {},
    '@ant-design/icons': {},
    clsx: noop,
    antd: { theme: {} },
    vaul: { Drawer: {} }
  });
  function render(next) {
    refIndex = 0;
    open = next;
    VirtualKeyboard();
    mounted = true;
  }
  function unmount() {
    for (const cleanup of cleanups.splice(0)) cleanup();
    refs.length = 0;
    mounted = false;
  }

  render(false);
  render(true);
  assert.equal(router.frames.length, 0);
  render(false);
  assert.equal(router.frames.length, 1);
  unmount();
  assert.equal(router.frames.length, 1);
  render(true);
  unmount();
  assert.equal(router.frames.length, 2);
  for (const frame of router.frames) {
    assert.equal(frame[2], router.InputSource.VirtualKeyboard);
    assert.deepEqual(frame.slice(13), new Uint8Array(8));
  }
});
