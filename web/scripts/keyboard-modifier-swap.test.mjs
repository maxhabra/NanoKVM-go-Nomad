import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';

import { loadModule } from './test-module.mjs';

const keymapFile = path.resolve(import.meta.dirname, '../src/lib/keymap.ts');
const keyboardFile = path.resolve(import.meta.dirname, '../src/lib/keyboard.ts');
const localStorageFile = path.resolve(import.meta.dirname, '../src/lib/localstorage.ts');

const keymap = loadModule(keymapFile);
const keyboardModule = loadModule(keyboardFile, { './keymap': keymap });

test('swaps only matching left and right Command/Ctrl codes', () => {
  const expected = new Map([
    ['ControlLeft', 'MetaLeft'],
    ['MetaLeft', 'ControlLeft'],
    ['ControlRight', 'MetaRight'],
    ['MetaRight', 'ControlRight']
  ]);

  for (const [code, mapped] of expected) {
    assert.equal(keymap.mapCommandCtrlCode(code, false), code);
    assert.equal(keymap.mapCommandCtrlCode(code, true), mapped);
  }

  for (const code of ['ShiftLeft', 'AltRight', 'KeyA']) {
    assert.equal(keymap.mapCommandCtrlCode(code, true), code);
  }
});

test('builds swapped HID modifier reports and releases the same mapped bit', () => {
  const { KeyboardReport } = keyboardModule;
  const cases = [
    ['ControlLeft', keymap.ModifierBits.LeftMeta],
    ['MetaLeft', keymap.ModifierBits.LeftCtrl],
    ['ControlRight', keymap.ModifierBits.RightMeta],
    ['MetaRight', keymap.ModifierBits.RightCtrl]
  ];

  for (const [code, expectedBit] of cases) {
    const keyboard = new KeyboardReport();
    assert.equal(keyboard.keyDown(code, true)[0], expectedBit);
    assert.equal(keyboard.keyUp(code, true)[0], 0);
  }

  const keyboard = new KeyboardReport();
  assert.equal(keyboard.keyDown('ControlLeft')[0], keymap.ModifierBits.LeftCtrl);
});

test('persists the browser-local swap preference', () => {
  const values = new Map();
  const localStorage = {
    getItem(key) {
      return values.has(key) ? values.get(key) : null;
    },
    removeItem(key) {
      values.delete(key);
    },
    setItem(key, value) {
      values.set(key, String(value));
    }
  };
  const storage = loadModule(localStorageFile, {}, { localStorage });

  assert.equal(storage.getKeyboardSwapCommandCtrl(), false);
  storage.setKeyboardSwapCommandCtrl(true);
  assert.equal(storage.getKeyboardSwapCommandCtrl(), true);
  storage.setKeyboardSwapCommandCtrl(false);
  assert.equal(storage.getKeyboardSwapCommandCtrl(), false);
});

test('defaults to disabled when browser storage is unavailable', () => {
  const storage = loadModule(localStorageFile);
  assert.equal(storage.getKeyboardSwapCommandCtrl(), false);
});
